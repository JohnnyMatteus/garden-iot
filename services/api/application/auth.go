package application

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/JohnnyMatteus/garden-iot/services/api/domain"
)

type UserStore interface {
	// FindUser devolve ErrNotFound quando o e-mail não existe. Lê entre tenants: é o único ponto sem RLS.
	FindUser(ctx context.Context, email string) (domain.User, error)
}

type PasswordVerifier interface {
	Verify(hash, password string) bool
}

type TokenIssuer interface {
	Issue(p domain.Principal, ttl time.Duration, now time.Time) (string, error)
}

// Authenticator troca e-mail e senha por um JWT. O tenant e o papel vêm do cadastro, nunca do pedido.
type Authenticator struct {
	Users     UserStore
	Passwords PasswordVerifier
	Tokens    TokenIssuer
	Clock     Clock
	TTL       time.Duration
	Throttle  *Throttle
	// DummyHash é comparado quando o e-mail não existe, para que o tempo de resposta não revele o cadastro.
	DummyHash string
}

type Session struct {
	Token     string
	ExpiresAt time.Time
	Principal domain.Principal
}

// Login bloqueia por e-mail e origem depois de falhas repetidas (ver Throttle).
func (a *Authenticator) Login(ctx context.Context, email, password, origin string) (Session, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	key := email + "|" + origin
	now := a.Clock.Now()
	if !a.Throttle.Allow(key, now) {
		return Session{}, domain.ErrTooManyAttempts
	}
	u, err := a.Users.FindUser(ctx, email)
	switch {
	case err == nil:
	case err == domain.ErrNotFound:
		a.Passwords.Verify(a.DummyHash, password)
		a.Throttle.Fail(key, now)
		return Session{}, domain.ErrUnauthenticated
	default:
		return Session{}, err
	}
	if !a.Passwords.Verify(u.PasswordHash, password) {
		a.Throttle.Fail(key, now)
		return Session{}, domain.ErrUnauthenticated
	}
	a.Throttle.Reset(key)
	p := domain.Principal{Subject: u.Email, TenantID: u.TenantID, Role: u.Role}
	tok, err := a.Tokens.Issue(p, a.TTL, now)
	if err != nil {
		return Session{}, err
	}
	return Session{Token: tok, ExpiresAt: now.Add(a.TTL), Principal: p}, nil
}

// Throttle conta falhas por chave numa janela deslizante, em memória: serve a uma réplica da API.
// Com várias réplicas o limite passa a valer por réplica; mover para Redis se isso importar.
type Throttle struct {
	Max    int
	Window time.Duration

	mu    sync.Mutex
	fails map[string][]time.Time
}

func NewThrottle(max int, window time.Duration) *Throttle {
	return &Throttle{Max: max, Window: window, fails: map[string][]time.Time{}}
}

func (t *Throttle) prune(key string, now time.Time) []time.Time {
	kept := t.fails[key][:0]
	for _, at := range t.fails[key] {
		if now.Sub(at) < t.Window {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(t.fails, key)
	} else {
		t.fails[key] = kept
	}
	return kept
}

func (t *Throttle) Allow(key string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.prune(key, now)) < t.Max
}

func (t *Throttle) Fail(key string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.fails[key] = append(t.prune(key, now), now)
}

func (t *Throttle) Reset(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.fails, key)
}
