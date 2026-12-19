// Package auth ports TorrentRuler.Infrastructure.Auth: ASP.NET Core Identity's PasswordHasher
// (IdentityV3 mode, defaults), the user service and the setup-state accessor.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"hash"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// VerifyResult is PasswordVerificationResult.
type VerifyResult int

const (
	Failed VerifyResult = iota
	Success
	SuccessRehashNeeded
)

const (
	iterCount  = 100_000
	saltSize   = 16
	subkeySize = 32
	prfSHA1    = 0
	prfSHA256  = 1
	prfSHA512  = 2
)

func prfHash(prf uint32) func() hash.Hash {
	switch prf {
	case prfSHA1:
		return sha1.New
	case prfSHA256:
		return sha256.New
	case prfSHA512:
		return sha512.New
	}
	return nil
}

// HashPassword is PasswordHasher.HashPassword (v3: PBKDF2-HMACSHA512, 100,000 iterations,
// 128-bit salt, 256-bit subkey).
func HashPassword(password string) string {
	salt := make([]byte, saltSize)
	rand.Read(salt)
	sub, _ := pbkdf2.Key(sha512.New, password, salt, iterCount, subkeySize)
	out := make([]byte, 13, 13+saltSize+subkeySize)
	out[0] = 0x01
	binary.BigEndian.PutUint32(out[1:], prfSHA512)
	binary.BigEndian.PutUint32(out[5:], iterCount)
	binary.BigEndian.PutUint32(out[9:], saltSize)
	out = append(append(out, salt...), sub...)
	return base64.StdEncoding.EncodeToString(out)
}

// VerifyHashedPassword is PasswordHasher.VerifyHashedPassword. Malformed base64 raises the
// FormatException Convert.FromBase64String does.
func VerifyHashedPassword(hashed, provided string) (VerifyResult, error) {
	b, err := dotnet.FromBase64String(hashed)
	if err != nil {
		return Failed, err
	}
	if len(b) == 0 {
		return Failed, nil
	}
	switch b[0] {
	case 0:
		if verifyV2(b, provided) {
			return SuccessRehashNeeded, nil
		}
		return Failed, nil
	case 1:
		ok, iter, prf := verifyV3(b, provided)
		switch {
		case !ok:
			return Failed, nil
		case iter < iterCount, prf == prfSHA1 || prf == prfSHA256:
			return SuccessRehashNeeded, nil
		}
		return Success, nil
	}
	return Failed, nil
}

func verifyV2(b []byte, password string) bool {
	if len(b) != 49 {
		return false
	}
	sub, err := pbkdf2.Key(sha1.New, password, b[1:17], 1000, 32)
	return err == nil && subtle.ConstantTimeCompare(sub, b[17:49]) == 1
}

// verifyV3 mirrors VerifyHashedPasswordV3, where any exception (short buffer, bad PRF,
// non-positive iteration count) means "not verified".
func verifyV3(b []byte, password string) (ok bool, iter int32, prf uint32) {
	if len(b) < 5 {
		return false, 0, prfSHA1
	}
	prf = binary.BigEndian.Uint32(b[1:])
	if len(b) < 9 {
		return false, 0, prf
	}
	iter = int32(binary.BigEndian.Uint32(b[5:]))
	if len(b) < 13 {
		return false, iter, prf
	}
	saltLen := int32(binary.BigEndian.Uint32(b[9:]))
	if saltLen < 16 || int64(saltLen) > int64(len(b)-13) {
		return false, iter, prf
	}
	subLen := len(b) - 13 - int(saltLen)
	if subLen < 16 {
		return false, iter, prf
	}
	h := prfHash(prf)
	if h == nil || iter <= 0 {
		return false, iter, prf
	}
	sub, err := pbkdf2.Key(h, password, b[13:13+saltLen], int(iter), subLen)
	if err != nil {
		return false, iter, prf
	}
	return subtle.ConstantTimeCompare(sub, b[13+saltLen:]) == 1, iter, prf
}
