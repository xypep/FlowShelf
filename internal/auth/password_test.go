package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash is not argon2id PHC with the expected parameters: %s", hash)
	}
	ok, rehash, err := VerifyPassword(hash, "correct horse battery")
	if err != nil || !ok || rehash {
		t.Errorf("correct password: ok=%v rehash=%v err=%v", ok, rehash, err)
	}
	ok, _, err = VerifyPassword(hash, "correct horse battery!")
	if err != nil || ok {
		t.Errorf("wrong password accepted: ok=%v err=%v", ok, err)
	}
	ok, _, err = VerifyPassword(hash, "")
	if err != nil || ok {
		t.Errorf("empty password accepted: ok=%v err=%v", ok, err)
	}
}

func TestHashesAreSalted(t *testing.T) {
	a, _ := HashPassword("same password")
	b, _ := HashPassword("same password")
	if a == b {
		t.Error("two hashes of the same password are identical; salt is missing")
	}
	if strings.Contains(a, "same password") {
		t.Error("hash contains the plain password")
	}
}

func TestUnicodeAndLongPasswords(t *testing.T) {
	for _, pw := range []string{"пароль-密码-🔑-secret", strings.Repeat("a", 200)} {
		hash, err := HashPassword(pw)
		if err != nil {
			t.Fatal(err)
		}
		if ok, _, _ := VerifyPassword(hash, pw); !ok {
			t.Errorf("password %q did not verify", pw[:10])
		}
		if ok, _, _ := VerifyPassword(hash, pw+"x"); ok {
			t.Errorf("modified password %q verified", pw[:10])
		}
	}
}

func TestNeedsRehashForWeakerParams(t *testing.T) {
	weak := Params{Memory: 8 * 1024, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}
	hash, err := hashWith("old password", weak)
	if err != nil {
		t.Fatal(err)
	}
	ok, rehash, err := VerifyPassword(hash, "old password")
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if !rehash {
		t.Error("hash with weaker parameters should be flagged for rehash")
	}
}

func TestVerifyRejectsMalformedHashes(t *testing.T) {
	valid, _ := HashPassword("x")
	parts := strings.Split(valid, "$")
	cases := []string{
		"",
		"plaintext",
		"$2a$10$abcdefghijklmnopqrstuv", // bcrypt
		"$argon2i$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$aGFzaA", // wrong variant
		"$argon2id$v=18$m=19456,t=2,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=0,t=2,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=4294967295,t=2,p=1$" + parts[4] + "$" + parts[5], // memory bomb
		"$argon2id$v=19$m=19456,t=2,p=1$!!!$" + parts[5],
		"$argon2id$v=19$m=19456,t=2,p=1$" + parts[4] + "$",
	}
	for _, encoded := range cases {
		ok, _, err := VerifyPassword(encoded, "x")
		if ok || !errors.Is(err, ErrInvalidHash) {
			t.Errorf("VerifyPassword(%q) = ok %v, err %v; want ErrInvalidHash", encoded, ok, err)
		}
	}
}
