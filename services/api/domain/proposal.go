package domain

import (
	"errors"
	"strings"
	"time"
)

// ProposalTTL: depois disso as condições que justificaram a proposta podem ter mudado, então ela não pode mais ser aprovada.
const ProposalTTL = 30 * time.Minute

type ProposalStatus string

const (
	ProposalPending  ProposalStatus = "pending"
	ProposalApproved ProposalStatus = "approved"
	ProposalRejected ProposalStatus = "rejected"
	ProposalBlocked  ProposalStatus = "blocked" // a política de segurança ou o filtro de conteúdo barrou na criação
)

type Confidence string

const (
	ConfidenceHigh   Confidence = "high"
	ConfidenceMedium Confidence = "medium"
	ConfidenceLow    Confidence = "low"
)

func (c Confidence) Valid() bool {
	return c == ConfidenceHigh || c == ConfidenceMedium || c == ConfidenceLow
}

// Proposal é uma sugestão de rega feita pelo assistente. Não é um comando.
type Proposal struct {
	ID              string
	GardenID        string
	BedID           string
	NodeID          string
	DurationSeconds int
	Rationale       string
	Sources         []string
	Confidence      Confidence
	Status          ProposalStatus
	Violations      []Violation
	RequestedBy     string
	CreatedAt       time.Time
	DecidedBy       string
	DecidedAt       *time.Time
	CommandID       string
}

func (p Proposal) Expired(now time.Time) bool { return now.Sub(p.CreatedAt) > ProposalTTL }

// Advice é a resposta estruturada do provedor de IA, ainda não confiável.
type Advice struct {
	Irrigate        bool
	DurationSeconds int
	Rationale       string
	Sources         []string
	Confidence      Confidence
}

var ErrAdvisorUnavailable = errors.New("assistente de IA não configurado ou indisponível")

// forbiddenTerms: o assistente não recomenda defensivos nem dosagens (design doc, seção 2 e ADR 0006). É um filtro
// determinístico sobre o texto devolvido; o prompt também pede isso, mas só o código garante.
var forbiddenTerms = []string{
	"agrotóxico", "agrotoxico", "defensivo", "fungicida", "inseticida", "herbicida", "pesticida", "acaricida",
	"veneno", "calda", "dosagem", "dose de", "ml/l", "g/l", "ml por litro", "mg/l",
}

// MentionsChemicals diz se o texto cita produto químico ou dosagem.
func MentionsChemicals(text string) bool {
	t := strings.ToLower(text)
	for _, w := range forbiddenTerms {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}

// Validate confere o que o provedor devolveu. maxDuration é o teto da política de rega.
func (a Advice) Validate(maxDuration time.Duration) error {
	switch {
	case !a.Confidence.Valid():
		return errors.Join(ErrInvalidInput, errors.New("confiança inválida"))
	case strings.TrimSpace(a.Rationale) == "" || len(a.Rationale) > 1200:
		return errors.Join(ErrInvalidInput, errors.New("justificativa vazia ou longa demais"))
	case a.Irrigate && (a.DurationSeconds <= 0 || time.Duration(a.DurationSeconds)*time.Second > maxDuration):
		return errors.Join(ErrInvalidInput, errors.New("duração fora do teto da política"))
	case len(a.Sources) > 10:
		return errors.Join(ErrInvalidInput, errors.New("fontes demais"))
	}
	return nil
}
