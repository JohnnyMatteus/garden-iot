package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JohnnyMatteus/garden-iot/services/api/application"
	"github.com/JohnnyMatteus/garden-iot/services/api/domain"
	"github.com/JohnnyMatteus/garden-iot/services/api/infrastructure/auth"
)

type users map[string]domain.User

func (u users) FindUser(_ context.Context, email string) (domain.User, error) {
	if v, ok := u[email]; ok {
		return v, nil
	}
	return domain.User{}, domain.ErrNotFound
}

type fixedClock struct{ now *time.Time }

func (c fixedClock) Now() time.Time { return *c.now }

func newAuthenticator(t *testing.T, now *time.Time) *application.Authenticator {
	t.Helper()
	pw := auth.Bcrypt{}
	hash, err := pw.Hash("senha-correta-123")
	require.NoError(t, err)
	dummy, err := pw.Hash("x")
	require.NoError(t, err)
	jwt, err := auth.NewJWT("0123456789abcdef0123456789abcdef", "garden-api")
	require.NoError(t, err)
	return &application.Authenticator{
		Users:     users{"ana@demo.garden": {Email: "ana@demo.garden", TenantID: "demo", Role: domain.RoleOperator, PasswordHash: hash}},
		Passwords: pw, Tokens: jwt, Clock: fixedClock{now}, TTL: time.Hour,
		Throttle: application.NewThrottle(3, 10*time.Minute), DummyHash: dummy,
	}
}

func TestLoginIssuesTokenWithTenantAndRoleFromRegistry(t *testing.T) {
	now := time.Now()
	a := newAuthenticator(t, &now)
	s, err := a.Login(context.Background(), "  Ana@Demo.Garden ", "senha-correta-123", "10.0.0.1")
	require.NoError(t, err)
	jwt, _ := auth.NewJWT("0123456789abcdef0123456789abcdef", "garden-api")
	p, err := jwt.Verify(s.Token)
	require.NoError(t, err)
	assert.Equal(t, domain.Principal{Subject: "ana@demo.garden", TenantID: "demo", Role: domain.RoleOperator}, p)
}

func TestLoginDoesNotDistinguishUnknownUserFromWrongPassword(t *testing.T) {
	now := time.Now()
	a := newAuthenticator(t, &now)
	_, e1 := a.Login(context.Background(), "ana@demo.garden", "errada", "o")
	_, e2 := a.Login(context.Background(), "ninguem@demo.garden", "errada", "o")
	assert.ErrorIs(t, e1, domain.ErrUnauthenticated)
	assert.ErrorIs(t, e2, domain.ErrUnauthenticated)
}

func TestLoginBlocksAfterRepeatedFailuresAndRecoversAfterWindow(t *testing.T) {
	now := time.Now()
	a := newAuthenticator(t, &now)
	for i := 0; i < 3; i++ {
		_, err := a.Login(context.Background(), "ana@demo.garden", "errada", "o")
		require.ErrorIs(t, err, domain.ErrUnauthenticated)
	}
	// Bloqueado: nem a senha certa passa, para o atacante não saber quando acertou.
	_, err := a.Login(context.Background(), "ana@demo.garden", "senha-correta-123", "o")
	require.True(t, errors.Is(err, domain.ErrTooManyAttempts), "veio %v", err)
	// Outra origem não é afetada pela chave bloqueada.
	_, err = a.Login(context.Background(), "ana@demo.garden", "senha-correta-123", "outra")
	require.NoError(t, err)
	now = now.Add(11 * time.Minute)
	_, err = a.Login(context.Background(), "ana@demo.garden", "senha-correta-123", "o")
	require.NoError(t, err)
}
