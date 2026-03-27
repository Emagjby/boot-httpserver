package auth

import (
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestHashPassword(t *testing.T) {
	hash, err := HashPassword("04234")
	if err != nil {
		t.Fatalf("HashPassword returned error: %v", err)
	}

	if hash == "" {
		t.Fatal("HashPassword returned empty hash")
	}

	if hash == "04234" {
		t.Fatal("HashPassword returned raw password")
	}
}

func TestCheckPasswordHash(t *testing.T) {
	hash, err := HashPassword("04234")
	if err != nil {
		t.Fatalf("HashPassword returned error: %v", err)
	}

	match, err := CheckPasswordHash("04234", hash)
	if err != nil {
		t.Fatalf("CheckPasswordHash returned error: %v", err)
	}
	if !match {
		t.Fatal("CheckPasswordHash did not match valid password")
	}

	match, err = CheckPasswordHash("wrong", hash)
	if err != nil {
		t.Fatalf("CheckPasswordHash returned error for invalid password: %v", err)
	}
	if match {
		t.Fatal("CheckPasswordHash matched invalid password")
	}
}

func TestMakeAndValidateJWT(t *testing.T) {
	userID := uuid.New()
	secret := "supersecret"

	token, err := MakeJWT(userID, secret, time.Hour)
	if err != nil {
		t.Fatalf("MakeJWT returned error: %v", err)
	}

	validatedUserID, err := ValidateJWT(token, secret)
	if err != nil {
		t.Fatalf("ValidateJWT returned error: %v", err)
	}

	if validatedUserID != userID {
		t.Fatalf("ValidateJWT returned wrong user id: got %s want %s", validatedUserID, userID)
	}
}

func TestValidateJWTRejectsExpiredToken(t *testing.T) {
	userID := uuid.New()
	secret := "supersecret"

	token, err := MakeJWT(userID, secret, -time.Second)
	if err != nil {
		t.Fatalf("MakeJWT returned error: %v", err)
	}

	_, err = ValidateJWT(token, secret)
	if err == nil {
		t.Fatal("ValidateJWT accepted expired token")
	}
}

func TestValidateJWTRejectsWrongSecret(t *testing.T) {
	userID := uuid.New()

	token, err := MakeJWT(userID, "correct-secret", time.Hour)
	if err != nil {
		t.Fatalf("MakeJWT returned error: %v", err)
	}

	_, err = ValidateJWT(token, "wrong-secret")
	if err == nil {
		t.Fatal("ValidateJWT accepted token signed with wrong secret")
	}
}

func TestMakeRefreshToken(t *testing.T) {
	token := MakeRefreshToken()

	if len(token) != 64 {
		t.Fatalf("MakeRefreshToken returned wrong length: got %d want %d", len(token), 64)
	}

	if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(token) {
		t.Fatalf("MakeRefreshToken returned non-hex token: %q", token)
	}

	otherToken := MakeRefreshToken()
	if token == otherToken {
		t.Fatal("MakeRefreshToken returned duplicate token")
	}
}

func TestGetBearerToken(t *testing.T) {
	headers := http.Header{}
	headers.Set("Authorization", "Bearer token-123")

	token, err := GetBearerToken(headers)
	if err != nil {
		t.Fatalf("GetBearerToken returned error: %v", err)
	}

	if token != "token-123" {
		t.Fatalf("GetBearerToken returned wrong token: got %q want %q", token, "token-123")
	}
}

func TestGetBearerTokenTrimsWhitespace(t *testing.T) {
	headers := http.Header{}
	headers.Set("Authorization", "Bearer   token-123   ")

	token, err := GetBearerToken(headers)
	if err != nil {
		t.Fatalf("GetBearerToken returned error: %v", err)
	}

	if token != "token-123" {
		t.Fatalf("GetBearerToken returned wrong token: got %q want %q", token, "token-123")
	}
}

func TestGetBearerTokenMissingHeader(t *testing.T) {
	_, err := GetBearerToken(http.Header{})
	if err == nil {
		t.Fatal("GetBearerToken accepted missing authorization header")
	}
}

func TestGetBearerTokenRejectsInvalidScheme(t *testing.T) {
	headers := http.Header{}
	headers.Set("Authorization", "Basic token-123")

	_, err := GetBearerToken(headers)
	if err == nil {
		t.Fatal("GetBearerToken accepted invalid authorization scheme")
	}
}

func TestGetAPIKey(t *testing.T) {
	headers := http.Header{}
	headers.Set("Authorization", "ApiKey key-123")

	apiKey, err := GetAPIKey(headers)
	if err != nil {
		t.Fatalf("GetAPIKey returned error: %v", err)
	}

	if apiKey != "key-123" {
		t.Fatalf("GetAPIKey returned wrong api key: got %q want %q", apiKey, "key-123")
	}
}

func TestGetAPIKeyRejectsInvalidScheme(t *testing.T) {
	headers := http.Header{}
	headers.Set("Authorization", "Bearer key-123")

	_, err := GetAPIKey(headers)
	if err == nil {
		t.Fatal("GetAPIKey accepted invalid authorization scheme")
	}
}
