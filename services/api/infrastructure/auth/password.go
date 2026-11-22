package auth

import "golang.org/x/crypto/bcrypt"

// Bcrypt verifica senhas gravadas com bcrypt (custo escolhido na criação do hash).
type Bcrypt struct{}

func (Bcrypt) Verify(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// Hash gera o hash de uma senha nova; bcrypt recusa senhas com mais de 72 bytes.
func (Bcrypt) Hash(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	return string(h), err
}
