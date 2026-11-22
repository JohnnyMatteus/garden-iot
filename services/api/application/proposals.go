package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/JohnnyMatteus/garden-iot/services/api/domain"
)

const advisorTimeout = 45 * time.Second

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ProposeIrrigation pede uma sugestão ao assistente de IA e a guarda como proposta pendente. O assistente nunca
// aciona atuador (ADR 0006): a proposta só vira comando se o dono aprovar, e então passa pela política de segurança.
// Devolve nil quando o assistente entende que não há o que regar.
func (s *Service) ProposeIrrigation(ctx context.Context, p domain.Principal, gardenID, bedID string) (*domain.Proposal, domain.Advice, error) {
	if !p.Role.CanOperate() {
		return nil, domain.Advice{}, domain.ErrForbidden
	}
	if s.Advisor == nil || s.Proposals == nil {
		return nil, domain.Advice{}, domain.ErrAdvisorUnavailable
	}
	ov, err := s.Overview(ctx, p, gardenID)
	if err != nil {
		return nil, domain.Advice{}, err
	}
	var bed *domain.BedOverview
	for i := range ov.Beds {
		if ov.Beds[i].Bed.ID == bedID {
			bed = &ov.Beds[i]
		}
	}
	if bed == nil {
		return nil, domain.Advice{}, domain.ErrNotFound
	}
	if bed.ActuatorNodeID == "" {
		return nil, domain.Advice{}, fmt.Errorf("%w: canteiro sem nó atuador", domain.ErrInvalidInput)
	}

	in := AdvisorInput{
		GardenID: gardenID, BedID: bed.Bed.ID, BedName: clip(bed.Bed.Name, 80), Crop: clip(bed.Bed.Crop, 40),
		BandLowPct: bed.Band.Min, BandHighPct: bed.Band.Max, ValveOpen: bed.Irrigating(),
		MaxDurationSeconds: int(s.Policy.MaxDuration / time.Second),
	}
	if bed.Moisture != nil {
		in.MoisturePct = &bed.Moisture.Value
	}
	if bed.AirTemp != nil {
		in.AirTempC = &bed.AirTemp.Value
	}
	recent, err := s.BedDecisions(ctx, p, gardenID, bedID, 10)
	if err != nil {
		return nil, domain.Advice{}, err
	}
	for _, d := range recent {
		in.RecentDecisions = append(in.RecentDecisions, fmt.Sprintf("%s %s: %s", d.At.UTC().Format(time.RFC3339), d.Outcome, clip(d.Reason, 200)))
	}
	alerts, err := s.Alerts.List(ctx, p.TenantID, gardenID, true)
	if err != nil {
		return nil, domain.Advice{}, err
	}
	for _, a := range alerts {
		if a.NodeID != nil && (*a.NodeID == bed.SensorNodeID || *a.NodeID == bed.ActuatorNodeID) {
			in.OpenAlerts = append(in.OpenAlerts, clip(a.Kind+": "+a.Message, 200))
		}
	}

	actx, cancel := context.WithTimeout(ctx, advisorTimeout)
	defer cancel()
	advice, err := s.Advisor.Advise(actx, in)
	if err != nil {
		if errors.Is(err, domain.ErrAdvisorUnavailable) {
			return nil, domain.Advice{}, err
		}
		return nil, domain.Advice{}, fmt.Errorf("%w: %v", domain.ErrAdvisorUnavailable, err)
	}
	if err := advice.Validate(s.Policy.MaxDuration); err != nil {
		return nil, advice, fmt.Errorf("%w: resposta inválida do assistente: %v", domain.ErrAdvisorUnavailable, err)
	}
	if !advice.Irrigate {
		return nil, advice, nil
	}

	prop := domain.Proposal{
		ID: s.IDs.NewID(), GardenID: gardenID, BedID: bedID, NodeID: bed.ActuatorNodeID,
		DurationSeconds: advice.DurationSeconds, Rationale: advice.Rationale, Sources: advice.Sources,
		Confidence: advice.Confidence, Status: domain.ProposalPending, RequestedBy: p.Subject, CreatedAt: s.Clock.Now(),
	}
	// Filtro determinístico: o assistente não recomenda produto químico nem dosagem, qualquer que seja o prompt.
	if domain.MentionsChemicals(advice.Rationale + " " + strings.Join(advice.Sources, " ")) {
		prop.Status = domain.ProposalBlocked
		prop.Violations = append(prop.Violations, domain.Violation{Rule: "chemical", Reason: "a resposta cita produto químico ou dosagem, fora do escopo do assistente"})
	}
	// Pré-checagem pelas mesmas regras de segurança da rega manual; a aprovação as reavalia com as condições do momento.
	if prop.Status == domain.ProposalPending {
		node, err := s.Catalog.GetNode(ctx, p.TenantID, gardenID, bed.ActuatorNodeID)
		if err != nil {
			return nil, advice, err
		}
		cond, err := s.conditions(ctx, p.TenantID, node)
		if err != nil {
			return nil, advice, err
		}
		var pe *domain.PolicyError
		if err := s.Policy.Evaluate(p.Role, node, time.Duration(prop.DurationSeconds)*time.Second, cond); errors.As(err, &pe) {
			prop.Status = domain.ProposalBlocked
			prop.Violations = pe.Violations
		} else if err != nil {
			return nil, advice, err
		}
	}
	if err := s.Proposals.Create(ctx, p.TenantID, prop); err != nil {
		return nil, advice, err
	}
	return &prop, advice, nil
}

func (s *Service) ListProposals(ctx context.Context, p domain.Principal, gardenID string, status domain.ProposalStatus, limit int) ([]domain.Proposal, error) {
	if s.Proposals == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		return nil, fmt.Errorf("%w: limit máximo 200", domain.ErrInvalidInput)
	}
	if _, err := s.Catalog.GetGarden(ctx, p.TenantID, gardenID); err != nil {
		return nil, err
	}
	return s.Proposals.List(ctx, p.TenantID, gardenID, status, limit)
}

// ApproveProposal é o approval gate: só o dono aprova. A proposta é reservada antes (duas aprovações não geram dois
// comandos) e a rega passa pelo mesmo caminho da rega manual, com a política reavaliada agora.
func (s *Service) ApproveProposal(ctx context.Context, p domain.Principal, gardenID, id string) (domain.Command, error) {
	if err := requireOwner(p); err != nil {
		return domain.Command{}, err
	}
	if s.Proposals == nil {
		return domain.Command{}, domain.ErrAdvisorUnavailable
	}
	prop, err := s.Proposals.Get(ctx, p.TenantID, gardenID, id)
	if err != nil {
		return domain.Command{}, err
	}
	if prop.Status != domain.ProposalPending {
		return domain.Command{}, fmt.Errorf("%w: proposta %s", domain.ErrConflict, prop.Status)
	}
	if prop.Expired(s.Clock.Now()) {
		return domain.Command{}, fmt.Errorf("%w: proposta vencida, peça outra", domain.ErrConflict)
	}
	if err := s.Proposals.Transition(ctx, p.TenantID, id, domain.ProposalPending, domain.ProposalApproved, p.Subject, s.Clock.Now()); err != nil {
		return domain.Command{}, err
	}
	cmd, err := s.RequestIrrigation(ctx, p, gardenID, prop.NodeID, time.Duration(prop.DurationSeconds)*time.Second)
	if err != nil {
		// Política ou broker recusaram: a proposta volta a pendente para o dono decidir de novo.
		_ = s.Proposals.Transition(context.WithoutCancel(ctx), p.TenantID, id, domain.ProposalApproved, domain.ProposalPending, "", s.Clock.Now())
		return domain.Command{}, err
	}
	if err := s.Proposals.AttachCommand(ctx, p.TenantID, id, cmd.ID); err != nil {
		return cmd, err
	}
	return cmd, nil
}

func (s *Service) RejectProposal(ctx context.Context, p domain.Principal, gardenID, id string) error {
	if err := requireOwner(p); err != nil {
		return err
	}
	if s.Proposals == nil {
		return domain.ErrAdvisorUnavailable
	}
	if _, err := s.Proposals.Get(ctx, p.TenantID, gardenID, id); err != nil {
		return err
	}
	return s.Proposals.Transition(ctx, p.TenantID, id, domain.ProposalPending, domain.ProposalRejected, p.Subject, s.Clock.Now())
}
