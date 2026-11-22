// Comando useradd: cria ou troca a senha de um usuário do front. A senha vem de USERADD_PASSWORD ou do stdin,
// nunca de argumento (apareceria na lista de processos). Usa API_ADMIN_DATABASE_URL: o papel svc_api só lê a tabela.
// Uso: useradd <email> <tenant> <owner|operator|viewer>
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/JohnnyMatteus/garden-iot/services/api/domain"
	"github.com/JohnnyMatteus/garden-iot/services/api/infrastructure/auth"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 4 {
		return fmt.Errorf("uso: useradd <email> <tenant> <owner|operator|viewer>")
	}
	email, tenant, role := strings.ToLower(strings.TrimSpace(os.Args[1])), os.Args[2], domain.Role(os.Args[3])
	if !domain.ValidIdentifier(tenant) || !role.Valid() || !strings.Contains(email, "@") {
		return fmt.Errorf("e-mail, tenant ou papel inválido")
	}
	dsn := os.Getenv("API_ADMIN_DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("API_ADMIN_DATABASE_URL é obrigatória")
	}
	password := os.Getenv("USERADD_PASSWORD")
	if password == "" {
		fmt.Fprint(os.Stderr, "senha: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return fmt.Errorf("senha não informada")
		}
		password = strings.TrimRight(line, "\r\n")
	}
	if len(password) < 12 || len(password) > 72 {
		return fmt.Errorf("a senha precisa ter de 12 a 72 caracteres")
	}
	hash, err := auth.Bcrypt{}.Hash(password)
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, `INSERT INTO garden.app_user (email, tenant_id, role, password_hash) VALUES ($1, $2, $3, $4)
		ON CONFLICT (email) DO UPDATE SET tenant_id = EXCLUDED.tenant_id, role = EXCLUDED.role, password_hash = EXCLUDED.password_hash`,
		email, tenant, string(role), hash)
	return err
}
