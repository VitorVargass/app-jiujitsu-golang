package payments

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestAsaasDatabaseCredentialIsolation(t *testing.T) {
	t.Setenv("PAYMENTS_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	cipher, e := asaasCipher()
	if e != nil {
		t.Fatal(e)
	}
	encrypted, e := cipher.seal("asaas:academy-a", "connection-a", "private-api-key")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = cipher.open("asaas:academy-b", "connection-a", encrypted); e == nil {
		t.Fatal("credential shared between academies")
	}
	if _, e = cipher.open("academy-a", "connection-a", encrypted); e == nil {
		t.Fatal("credential shared across providers")
	}
	plain, e := cipher.open("asaas:academy-a", "connection-a", encrypted)
	if e != nil || plain != "private-api-key" {
		t.Fatal(e)
	}
	t.Setenv("PAYMENTS_MASTER_KEY", "")
	if _, e = asaasCipher(); e == nil {
		t.Fatal("missing encryption key accepted")
	}
}

func TestAutomaticAsaasInputValidation(t *testing.T) {
	_, _, in := pilotFixture(t, "sandbox")
	if !validAccountInput(in) {
		t.Fatal("valid input refused")
	}
	in.IncomeValue = json.Number("not-money")
	if validAccountInput(in) {
		t.Fatal("invalid income accepted")
	}
	in.IncomeValue = json.Number("1000")
	in.Email = "invalid"
	if validAccountInput(in) {
		t.Fatal("invalid email accepted")
	}
}
