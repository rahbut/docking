package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestHashAndVerifyArgon2id(t *testing.T) {
	hash, err := HashPassword("s3cr3t-passphrase!")
	require.NoError(t, err)
	assert.Contains(t, hash, "$argon2id$v=19$")
	assert.True(t, VerifyPassword(hash, "s3cr3t-passphrase!"))
	assert.False(t, VerifyPassword(hash, "wrong-password"))
}

func TestVerifyLegacyBcrypt(t *testing.T) {
	b, err := bcrypt.GenerateFromPassword([]byte("legacy-pw"), 4)
	require.NoError(t, err)
	assert.True(t, VerifyPassword(string(b), "legacy-pw"))
	assert.False(t, VerifyPassword(string(b), "nope"))
}

func TestGenerateAndHashToken(t *testing.T) {
	tok1, err := GenerateToken(32)
	require.NoError(t, err)
	tok2, err := GenerateToken(32)
	require.NoError(t, err)
	assert.NotEqual(t, tok1, tok2)
	assert.Len(t, HashToken(tok1), 64)
	assert.Equal(t, HashToken(tok1), HashToken(tok1))
}
