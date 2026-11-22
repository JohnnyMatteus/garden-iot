// Package domain contém o modelo e as regras de segurança da API, sem dependência de infraestrutura.
package domain

import (
	"errors"
	"regexp"
	"time"
)

var (
	ErrNotFound     = errors.New("não encontrado")
	ErrConflict     = errors.New("já existe")
	ErrForbidden    = errors.New("papel sem permissão")
	ErrInvalidInput = errors.New("entrada inválida")
	// ErrUnauthenticated cobre usuário inexistente e senha errada sem distingui-los.
	ErrUnauthenticated = errors.New("credenciais inválidas")
	ErrTooManyAttempts = errors.New("tentativas demais")
)

var identifierRE = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// ValidIdentifier diz se o texto serve como id de tenant, horta, canteiro ou nó.
func ValidIdentifier(s string) bool { return identifierRE.MatchString(s) }

type Role string

const (
	RoleOwner    Role = "owner"
	RoleOperator Role = "operator"
	RoleViewer   Role = "viewer"
)

func (r Role) Valid() bool { return r == RoleOwner || r == RoleOperator || r == RoleViewer }

// CanOperate: pode pedir rega e reconhecer alertas.
func (r Role) CanOperate() bool { return r == RoleOwner || r == RoleOperator }

// Principal é a identidade autenticada; o tenant sempre vem do token.
type Principal struct {
	Subject  string
	TenantID string
	Role     Role
}

// User é o cadastro de login do front-end; o hash nunca sai da API.
type User struct {
	Email        string
	TenantID     string
	Role         Role
	PasswordHash string
}

type Garden struct {
	ID        string
	Name      string
	CreatedAt time.Time
}

type IrrigationType string

const (
	Drip      IrrigationType = "drip"
	Sprinkler IrrigationType = "sprinkler"
)

type Bed struct {
	ID         string
	GardenID   string
	Name       string
	Crop       string
	Irrigation IrrigationType
}

// Cultivation é o contexto Cultivo de um canteiro: o que está plantado e os parâmetros da irrigação.
type Cultivation struct {
	BedID                string
	GardenID             string
	Crop                 string
	Stage                string
	StageProgress        float64
	PlantedOn            *time.Time
	AreaM2               float64
	FlowLpm              float64
	Lat, Lon             float64
	ElevationM           float64
	MoistureThresholdPct float64
}

var (
	cultivationCrops  = map[string]bool{"tomato": true, "lettuce": true, "carrot": true, "pepper": true}
	cultivationStages = map[string]bool{"initial": true, "development": true, "mid": true, "late": true}
)

// Validate espelha as restrições da tabela, para o erro chegar como 422 e não como falha do banco.
func (c Cultivation) Validate() error {
	switch {
	case !cultivationCrops[c.Crop]:
		return errors.Join(ErrInvalidInput, errors.New("cultura desconhecida"))
	case !cultivationStages[c.Stage]:
		return errors.Join(ErrInvalidInput, errors.New("estágio desconhecido"))
	case c.StageProgress < 0 || c.StageProgress > 1:
		return errors.Join(ErrInvalidInput, errors.New("stageProgress fora de 0..1"))
	case c.AreaM2 <= 0 || c.FlowLpm <= 0:
		return errors.Join(ErrInvalidInput, errors.New("área e vazão precisam ser positivas"))
	case c.Lat < -90 || c.Lat > 90 || c.Lon < -180 || c.Lon > 180:
		return errors.Join(ErrInvalidInput, errors.New("coordenadas fora da faixa"))
	case c.MoistureThresholdPct < 0 || c.MoistureThresholdPct > 100:
		return errors.Join(ErrInvalidInput, errors.New("limite de umidade fora de 0..100"))
	}
	return nil
}

type NodeKind string

const (
	SensorNode   NodeKind = "sensor"
	ActuatorNode NodeKind = "actuator"
)

type Node struct {
	ID         string
	GardenID   string
	Kind       NodeKind
	BedID      *string
	FwVersion  string
	LastSeenAt *time.Time
}

type Reading struct {
	NodeID   string
	SensorID string
	Kind     string
	ReadAt   time.Time
	Value    float64
	Unit     string
	Quality  string
}

type Valve string

const (
	ValveOpen   Valve = "open"
	ValveClosed Valve = "closed"
)

type ActuatorState struct {
	Valve   Valve
	FlowLpm *float64
	At      time.Time
}

// NodeState é o gêmeo digital: o que a nuvem quer (desejado) e o que o nó informou (reportado).
type NodeState struct {
	NodeID   string
	Desired  *ActuatorState
	Reported *ActuatorState
}

// InSync é verdadeiro quando o nó confirmou a posição desejada da válvula.
func (s NodeState) InSync() bool {
	if s.Desired == nil || s.Reported == nil {
		return s.Desired == nil && s.Reported == nil
	}
	return s.Desired.Valve == s.Reported.Valve
}

type Severity string

type Alert struct {
	ID             string
	GardenID       string
	NodeID         *string
	Severity       Severity
	Kind           string
	Message        string
	RaisedAt       time.Time
	AcknowledgedAt *time.Time
}

type CommandStatus string

const (
	CommandPending   CommandStatus = "pending"
	CommandSent      CommandStatus = "sent"
	CommandConfirmed CommandStatus = "confirmed"
	CommandRejected  CommandStatus = "rejected"
	CommandExpired   CommandStatus = "expired"
	CommandFailed    CommandStatus = "failed"
)

const ActionOpenValve = "open_valve"

type Command struct {
	ID              string
	GardenID        string
	NodeID          string
	Action          string
	DurationSeconds int
	Status          CommandStatus
	RequestedBy     string
	CreatedAt       time.Time
	ExpiresAt       time.Time
}
