package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/JohnnyMatteus/garden-iot/services/api/application"
	"github.com/JohnnyMatteus/garden-iot/services/api/domain"
)

// Fakes próprios (prefixo px) para não depender dos de outros arquivos de teste do pacote.

var pxNow = time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

type pxClock struct{ at *time.Time }

func (c pxClock) Now() time.Time { return *c.at }

type pxIDs struct{ n int }

func (i *pxIDs) NewID() string {
	i.n++
	return "00000000-0000-0000-0000-00000000000" + string(rune('0'+i.n))
}

type pxCatalog struct{ application.Catalog }

func (pxCatalog) GetGarden(context.Context, string, string) (domain.Garden, error) {
	return domain.Garden{ID: "h1"}, nil
}
func (pxCatalog) GetBed(context.Context, string, string, string) (domain.Bed, error) {
	return domain.Bed{ID: "c1", Irrigation: domain.Drip}, nil
}
func (pxCatalog) ListBeds(context.Context, string, string) ([]domain.Bed, error) {
	return []domain.Bed{{ID: "c1", Name: "Alface", Crop: "alface", Irrigation: domain.Drip}}, nil
}
func (pxCatalog) ListNodes(context.Context, string, string) ([]domain.Node, error) {
	c1 := "c1"
	return []domain.Node{{ID: "n1", Kind: domain.SensorNode, BedID: &c1}, {ID: "n3", Kind: domain.ActuatorNode, BedID: &c1}}, nil
}
func (pxCatalog) GetNode(_ context.Context, _, g, n string) (domain.Node, error) {
	c1 := "c1"
	return domain.Node{ID: n, GardenID: g, Kind: domain.ActuatorNode, BedID: &c1}, nil
}

type pxReadings struct {
	application.ReadingStore
	airTemp *float64
}

func (pxReadings) LatestByNode(context.Context, string, string, time.Time) ([]domain.Reading, error) {
	return nil, nil
}
func (r pxReadings) Latest(_ context.Context, _, _, kind string, _ time.Time) (*domain.Reading, error) {
	if kind == "air_temp_c" && r.airTemp != nil {
		return &domain.Reading{Value: *r.airTemp}, nil
	}
	return nil, nil
}

type pxTwin struct{ application.TwinStore }

func (pxTwin) States(context.Context, string, string) ([]domain.NodeState, error) { return nil, nil }
func (pxTwin) SetDesired(context.Context, string, string, string, domain.ActuatorState) error {
	return nil
}

type pxCommands struct{ application.CommandStore }

func (pxCommands) Recent(context.Context, string, string, string, int) ([]domain.Command, error) {
	return nil, nil
}
func (pxCommands) HasOpen(context.Context, string, string, string) (bool, error)         { return false, nil }
func (pxCommands) Create(context.Context, string, domain.Command) error                  { return nil }
func (pxCommands) SetStatus(context.Context, string, string, domain.CommandStatus) error { return nil }

type pxAlerts struct{ application.AlertStore }

func (pxAlerts) List(context.Context, string, string, bool) ([]domain.Alert, error) { return nil, nil }

type pxPublisher struct{ n int }

func (p *pxPublisher) Publish(context.Context, string, domain.Command) error { p.n++; return nil }

type pxAdvisor struct {
	advice domain.Advice
	err    error
	called int
}

func (a *pxAdvisor) Advise(context.Context, application.AdvisorInput) (domain.Advice, error) {
	a.called++
	return a.advice, a.err
}

type pxStore struct{ m map[string]*domain.Proposal }

func (s *pxStore) Create(_ context.Context, _ string, p domain.Proposal) error {
	s.m[p.ID] = &p
	return nil
}
func (s *pxStore) Get(_ context.Context, _, _, id string) (domain.Proposal, error) {
	if p, ok := s.m[id]; ok {
		return *p, nil
	}
	return domain.Proposal{}, domain.ErrNotFound
}
func (s *pxStore) List(context.Context, string, string, domain.ProposalStatus, int) ([]domain.Proposal, error) {
	return nil, nil
}
func (s *pxStore) Transition(_ context.Context, _, id string, from, to domain.ProposalStatus, by string, _ time.Time) error {
	p, ok := s.m[id]
	if !ok {
		return domain.ErrNotFound
	}
	if p.Status != from {
		return domain.ErrConflict
	}
	p.Status, p.DecidedBy = to, by
	return nil
}
func (s *pxStore) AttachCommand(_ context.Context, _, id, cmd string) error {
	s.m[id].CommandID = cmd
	return nil
}

type pxEnv struct {
	svc   *application.Service
	adv   *pxAdvisor
	store *pxStore
	pub   *pxPublisher
	now   *time.Time
}

func newPx(advice domain.Advice, airTemp *float64) pxEnv {
	now := pxNow
	adv := &pxAdvisor{advice: advice}
	store := &pxStore{m: map[string]*domain.Proposal{}}
	pub := &pxPublisher{}
	svc := &application.Service{
		Catalog: pxCatalog{}, Readings: pxReadings{airTemp: airTemp}, Twin: pxTwin{}, Commands: pxCommands{}, Alerts: pxAlerts{},
		Publisher: pub, Policy: domain.DefaultIrrigationPolicy(), Clock: pxClock{&now}, IDs: &pxIDs{},
		CommandTTL: 30 * time.Second, ConditionsMaxAge: time.Hour, Advisor: adv, Proposals: store,
	}
	return pxEnv{svc: svc, adv: adv, store: store, pub: pub, now: &now}
}

var (
	pxOwner    = domain.Principal{Subject: "dona", TenantID: "demo", Role: domain.RoleOwner}
	pxOperator = domain.Principal{Subject: "op", TenantID: "demo", Role: domain.RoleOperator}
	pxViewer   = domain.Principal{Subject: "leitor", TenantID: "demo", Role: domain.RoleViewer}
)

func goodAdvice() domain.Advice {
	return domain.Advice{Irrigate: true, DurationSeconds: 300, Rationale: "Solo abaixo da faixa há horas.", Sources: []string{"umidade 22%"}, Confidence: domain.ConfidenceMedium}
}

func TestProposalNeverActuatesBeforeApproval(t *testing.T) {
	e := newPx(goodAdvice(), nil)
	p, _, err := e.svc.ProposeIrrigation(context.Background(), pxOperator, "h1", "c1")
	if err != nil || p == nil || p.Status != domain.ProposalPending {
		t.Fatalf("proposta pendente esperada: %+v %v", p, err)
	}
	if e.pub.n != 0 {
		t.Fatal("propor não pode publicar comando")
	}
}

func TestOnlyOwnerApprovesAndApprovalPublishesThroughPolicy(t *testing.T) {
	e := newPx(goodAdvice(), nil)
	p, _, _ := e.svc.ProposeIrrigation(context.Background(), pxOperator, "h1", "c1")
	if _, err := e.svc.ApproveProposal(context.Background(), pxOperator, "h1", p.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operador não aprova: %v", err)
	}
	cmd, err := e.svc.ApproveProposal(context.Background(), pxOwner, "h1", p.ID)
	if err != nil || e.pub.n != 1 || cmd.NodeID != "n3" || cmd.DurationSeconds != 300 {
		t.Fatalf("aprovação deveria publicar 1 comando: %+v %v (publicados %d)", cmd, err, e.pub.n)
	}
	if got := e.store.m[p.ID]; got.Status != domain.ProposalApproved || got.CommandID != cmd.ID {
		t.Fatalf("proposta mal registrada: %+v", got)
	}
	if _, err := e.svc.ApproveProposal(context.Background(), pxOwner, "h1", p.ID); !errors.Is(err, domain.ErrConflict) || e.pub.n != 1 {
		t.Fatalf("segunda aprovação não pode gerar outro comando: %v (publicados %d)", err, e.pub.n)
	}
}

func TestViewerCannotAskForProposals(t *testing.T) {
	e := newPx(goodAdvice(), nil)
	if _, _, err := e.svc.ProposeIrrigation(context.Background(), pxViewer, "h1", "c1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("leitor não pede proposta: %v", err)
	}
	if e.adv.called != 0 {
		t.Fatal("o assistente nem deve ser chamado")
	}
}

func TestChemicalRecommendationIsBlockedDeterministically(t *testing.T) {
	a := goodAdvice()
	a.Rationale = "Aplicar fungicida na dosagem de 2 ml/L e regar."
	e := newPx(a, nil)
	p, _, err := e.svc.ProposeIrrigation(context.Background(), pxOperator, "h1", "c1")
	if err != nil || p.Status != domain.ProposalBlocked || len(p.Violations) == 0 || p.Violations[0].Rule != "chemical" {
		t.Fatalf("proposta com produto químico deveria nascer bloqueada: %+v %v", p, err)
	}
	if _, err := e.svc.ApproveProposal(context.Background(), pxOwner, "h1", p.ID); !errors.Is(err, domain.ErrConflict) || e.pub.n != 0 {
		t.Fatalf("proposta bloqueada não pode ser aprovada: %v", err)
	}
}

func TestSafetyPolicyBlocksAtCreationAndAtApproval(t *testing.T) {
	frost := 0.0
	e := newPx(goodAdvice(), &frost)
	p, _, err := e.svc.ProposeIrrigation(context.Background(), pxOperator, "h1", "c1")
	if err != nil || p.Status != domain.ProposalBlocked {
		t.Fatalf("geada deveria bloquear a proposta: %+v %v", p, err)
	}

	// Condições boas na criação, geada na aprovação: a política é reavaliada e a proposta volta a pendente.
	ok := newPx(goodAdvice(), nil)
	q, _, _ := ok.svc.ProposeIrrigation(context.Background(), pxOperator, "h1", "c1")
	ok.svc.Readings = pxReadings{airTemp: &frost}
	_, err = ok.svc.ApproveProposal(context.Background(), pxOwner, "h1", q.ID)
	var pe *domain.PolicyError
	if !errors.As(err, &pe) || ok.pub.n != 0 {
		t.Fatalf("a política deveria barrar na aprovação: %v (publicados %d)", err, ok.pub.n)
	}
	if ok.store.m[q.ID].Status != domain.ProposalPending {
		t.Fatalf("depois da recusa a proposta volta a pendente: %s", ok.store.m[q.ID].Status)
	}
}

func TestExpiredProposalCannotBeApproved(t *testing.T) {
	e := newPx(goodAdvice(), nil)
	p, _, _ := e.svc.ProposeIrrigation(context.Background(), pxOperator, "h1", "c1")
	*e.now = e.now.Add(domain.ProposalTTL + time.Minute)
	if _, err := e.svc.ApproveProposal(context.Background(), pxOwner, "h1", p.ID); !errors.Is(err, domain.ErrConflict) || e.pub.n != 0 {
		t.Fatalf("proposta vencida: %v", err)
	}
}

func TestAdvisorFailuresAreUnavailableAndStoreNothing(t *testing.T) {
	over := goodAdvice()
	over.DurationSeconds = 99999
	e := newPx(over, nil)
	if _, _, err := e.svc.ProposeIrrigation(context.Background(), pxOperator, "h1", "c1"); !errors.Is(err, domain.ErrAdvisorUnavailable) || len(e.store.m) != 0 {
		t.Fatalf("duração acima do teto deveria ser descartada: %v", err)
	}
	off := newPx(goodAdvice(), nil)
	off.svc.Advisor = nil
	if _, _, err := off.svc.ProposeIrrigation(context.Background(), pxOperator, "h1", "c1"); !errors.Is(err, domain.ErrAdvisorUnavailable) {
		t.Fatalf("sem assistente configurado: %v", err)
	}
}

func TestNothingToIrrigateStoresNoProposal(t *testing.T) {
	e := newPx(domain.Advice{Irrigate: false, Rationale: "Solo dentro da faixa.", Confidence: domain.ConfidenceHigh}, nil)
	p, adv, err := e.svc.ProposeIrrigation(context.Background(), pxOperator, "h1", "c1")
	if err != nil || p != nil || adv.Rationale == "" || len(e.store.m) != 0 {
		t.Fatalf("sem rega: %+v %v", p, err)
	}
}
