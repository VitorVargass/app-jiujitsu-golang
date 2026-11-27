package payments

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type pilotTransport func(*http.Request) (*http.Response, error)

func (f pilotTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func pilotFixture(t *testing.T, env string) (Asaas, PilotSetup, PilotAccountInput) {
	t.Helper()
	c, err := PilotClient(env, strings.Repeat("p", 30))
	if err != nil {
		t.Fatal(err)
	}
	s := PilotSetup{AcademyID: "22222222-2222-4222-8222-222222222222", Environment: env, APIOrigin: "https://api.example.com", WebhookEmail: "ops@example.com", Output: filepath.Join(t.TempDir(), "asaas-connections.private.json")}
	in := PilotAccountInput{Name: "Academia Piloto", Email: "owner@example.com", CPFCNPJ: "11222333000181", CompanyType: "MEI", TaxRegime: "MEI", MobilePhone: "11999999999", IncomeValue: json.Number("1000.00"), Address: "Rua A", AddressNumber: "1", Province: "Centro", PostalCode: "01001000"}
	return c, s, in
}

func TestPilotSubaccountConfiguration(t *testing.T) {
	c, s, in := pilotFixture(t, "sandbox")
	posts := 0
	c.HTTP.Transport = pilotTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api-sandbox.asaas.com" || r.Header.Get("access_token") != strings.Repeat("p", 30) {
			t.Fatal("wrong destination/credential")
		}
		body := `{"data":[]}`
		if r.Method == "POST" {
			posts++
			var payload struct {
				Webhooks []struct {
					URL   string `json:"url"`
					Token string `json:"authToken"`
				} `json:"webhooks"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if len(payload.Webhooks) != 1 || len(payload.Webhooks[0].Token) < 32 || !strings.HasPrefix(payload.Webhooks[0].URL, "https://api.example.com/v1/webhooks/asaas/") {
				t.Fatal("invalid callback")
			}
			body = `{"id":"acc_pilot","walletId":"wallet_pilot","apiKey":"subaccount-secret-at-least-20-chars"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	callback, err := c.CreatePilot(context.Background(), s, in)
	if err != nil || callback == "" {
		t.Fatal(callback, err)
	}
	manager, err := Load(nil, s.Output)
	if err != nil || manager.Clients[s.AcademyID].Connection.APIKey != "subaccount-secret-at-least-20-chars" {
		t.Fatal("output is not compatible with app", err)
	}
	if _, err = c.CreatePilot(context.Background(), s, in); err == nil || posts != 1 {
		t.Fatal("repeated creation allowed", err, posts)
	}
	recovery, err := os.ReadFile(s.Output + ".recovery")
	if err != nil || !strings.Contains(string(recovery), "subaccount-secret-at-least-20-chars") {
		t.Fatal("recovery missing", err)
	}
}

func TestPilotProductionAndUncertainCreation(t *testing.T) {
	c, s, in := pilotFixture(t, "production")
	calls := 0
	c.HTTP.Transport = pilotTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method == "POST" {
			return nil, errors.New("simulated lost response")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[]}`)), Header: make(http.Header)}, nil
	})
	if _, err := c.CreatePilot(context.Background(), s, in); err == nil || calls != 0 {
		t.Fatal("production was not guarded")
	}
	s.ConfirmProduction = true
	if _, err := c.CreatePilot(context.Background(), s, in); err == nil {
		t.Fatal("expected uncertain response")
	}
	data, _ := os.ReadFile(s.Output)
	if !strings.Contains(string(data), "creation_uncertain") {
		t.Fatal("uncertain journal lost")
	}
	if _, err := Load(nil, s.Output); err == nil {
		t.Fatal("uncertain journal accepted as connection")
	}
	before := calls
	if _, err := c.CreatePilot(context.Background(), s, in); err == nil || calls != before+1 {
		t.Fatal("POST retried")
	}
}

func TestPilotDuplicateDocumentAndValidation(t *testing.T) {
	c, s, in := pilotFixture(t, "sandbox")
	posts := 0
	c.HTTP.Transport = pilotTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			posts++
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"existing"}]}`)), Header: make(http.Header)}, nil
	})
	if _, err := c.CreatePilot(context.Background(), s, in); err == nil || posts != 0 {
		t.Fatal("duplicate created")
	}
	in.CPFCNPJ = "invalid"
	if _, err := c.CreatePilot(context.Background(), s, in); err == nil {
		t.Fatal("invalid document accepted")
	}
	if _, err := PilotClient("typo", strings.Repeat("x", 30)); err == nil {
		t.Fatal("invalid environment accepted")
	}
}

func TestPilotFeeEvidence(t *testing.T) {
	for _, tc := range []struct{ name, env, status, method, net, expected string }{
		{"free", "production", "RECEIVED", "PIX", "10.00", "líquido integral"},
		{"fee", "production", "RECEIVED", "PIX", "9.01", "desconto de tarifa"},
		{"pending", "production", "PENDING", "PIX", "10.00", "aguarde Pix"},
		{"confirmed", "production", "CONFIRMED", "PIX", "10.00", "aguarde Pix"},
		{"sandbox", "sandbox", "RECEIVED", "PIX", "10.00", "não comprova"},
		{"missing", "production", "RECEIVED", "PIX", "", "não informado"},
		{"card", "production", "RECEIVED", "CREDIT_CARD", "10.00", "aguarde Pix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := pilotReport(tc.env, Payment{ID: "pay_test", Status: tc.status, BillingType: tc.method, Value: json.Number("10.00"), NetValue: json.Number(tc.net)})
			if err != nil || !strings.Contains(r.Conclusion, tc.expected) {
				t.Fatal(r, err)
			}
			if tc.name == "fee" && (r.FeeCents == nil || *r.FeeCents != 99) {
				t.Fatal("fee precision", r)
			}
		})
	}
	if _, err := pilotReport("production", Payment{Value: json.Number("10"), NetValue: json.Number("11")}); err == nil {
		t.Fatal("invalid net accepted")
	}
}

func TestPilotInspectUsesSubaccountAndDoesNotMutate(t *testing.T) {
	c, err := PilotClient("production", "subaccount-only-secret-at-least-20")
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP.Transport = pilotTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != "https://api.asaas.com/v3/payments/pay_pilot" || r.Header.Get("access_token") != "subaccount-only-secret-at-least-20" {
			t.Fatal("unexpected mutation, account or path")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"pay_pilot","billingType":"PIX","status":"RECEIVED","value":10.00,"netValue":10.00}`)), Header: make(http.Header)}, nil
	})
	r, err := c.InspectPilotPayment(context.Background(), "pay_pilot")
	if err != nil || r.NetCents == nil || *r.NetCents != 1000 || r.FeeCents == nil || *r.FeeCents != 0 {
		t.Fatal(r, err)
	}
	serialized, _ := json.Marshal(r)
	if strings.Contains(string(serialized), "secret") {
		t.Fatal("credential in report")
	}
}
