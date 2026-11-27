package payments

// Operator-assisted pilot. This deliberately does not create accounts at API
// startup or retry POST /accounts: an uncertain response can still incur a fee.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"strings"
	"tatame/backend/internal/billing"
	"tatame/backend/internal/core"
	"time"
)

type PilotAccountInput struct {
	Name          string      `json:"name"`
	Email         string      `json:"email"`
	CPFCNPJ       string      `json:"cpfCnpj"`
	BirthDate     string      `json:"birthDate,omitempty"`
	CompanyType   string      `json:"companyType,omitempty"`
	TaxRegime     string      `json:"taxRegime,omitempty"`
	MobilePhone   string      `json:"mobilePhone"`
	IncomeValue   json.Number `json:"incomeValue"`
	Address       string      `json:"address"`
	AddressNumber string      `json:"addressNumber"`
	Complement    string      `json:"complement,omitempty"`
	Province      string      `json:"province"`
	PostalCode    string      `json:"postalCode"`
}

type PilotSetup struct {
	AcademyID         string
	Environment       string
	APIOrigin         string
	WebhookEmail      string
	Output            string
	ConfirmProduction bool
}

// PilotClient only accepts official origins. Tests inject an HTTP transport,
// rather than relaxing the credential destination validation.
func PilotClient(environment, key string) (Asaas, error) {
	host := "api-sandbox.asaas.com"
	if environment == "production" {
		host = "api.asaas.com"
	} else if environment != "sandbox" {
		return Asaas{}, errors.New("ambiente deve ser sandbox ou production")
	}
	if len(strings.TrimSpace(key)) < 20 {
		return Asaas{}, errors.New("chave Asaas ausente ou inválida; configure no ambiente, nunca nos argumentos")
	}
	return Asaas{Connection: Connection{Environment: environment, BaseURL: "https://" + host + "/v3", APIKey: key}, HTTP: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c Asaas) CreatePilot(ctx context.Context, setup PilotSetup, in PilotAccountInput) (string, error) {
	if !core.ValidID(setup.AcademyID) || setup.Environment != c.Connection.Environment || setup.Output == "" {
		return "", errors.New("informe academy UUID, ambiente e arquivo de saída")
	}
	if setup.Environment == "production" && !setup.ConfirmProduction {
		return "", errors.New("criação em produção tem custo: exige -confirm-production; use sandbox para desenvolver")
	}
	u, err := url.Parse(setup.APIOrigin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", errors.New("api-origin deve ser a origem HTTPS pública do backend, sem caminho")
	}
	for _, value := range []string{in.Name, in.Email, in.CPFCNPJ, in.MobilePhone, in.Address, in.AddressNumber, in.Province, in.PostalCode, setup.WebhookEmail} {
		if strings.TrimSpace(value) == "" {
			return "", errors.New("preencha os campos cadastrais e webhook-email")
		}
	}
	if !billing.ValidDocument(in.CPFCNPJ) {
		return "", errors.New("cpfCnpj deve conter um CPF/CNPJ válido, somente números")
	}
	for _, email := range []string{in.Email, setup.WebhookEmail} {
		parsed, e := mail.ParseAddress(email)
		if e != nil || parsed.Address != email {
			return "", errors.New("email inválido")
		}
	}
	if len(in.CPFCNPJ) == 11 {
		if _, e := time.Parse("2006-01-02", in.BirthDate); e != nil || in.CompanyType != "" || in.TaxRegime != "" {
			return "", errors.New("pessoa física exige birthDate YYYY-MM-DD, sem companyType/taxRegime")
		}
	} else if in.BirthDate != "" || (in.CompanyType != "MEI" && in.CompanyType != "LIMITED" && in.CompanyType != "INDIVIDUAL" && in.CompanyType != "ASSOCIATION") {
		return "", errors.New("pessoa jurídica exige companyType válido e não utiliza birthDate")
	}
	if n, e := billing.Cents(in.IncomeValue.String()); e != nil || n < 0 {
		return "", errors.New("incomeValue deve ser uma renda mensal válida em reais")
	}
	// Refuse an existing document, even if associated with a different email.
	var existing struct {
		Data []json.RawMessage `json:"data"`
	}
	if err = c.request(ctx, "GET", "/accounts?limit=1&cpfCnpj="+url.QueryEscape(in.CPFCNPJ), nil, &existing); err != nil {
		return "", err
	}
	if len(existing.Data) != 0 {
		return "", errors.New("já existe uma subconta com esse documento; confira no Asaas em vez de criar outra")
	}
	// Exclusive journal is created BEFORE the mutation. On any failure it stays
	// in place and blocks a repeat with the same output. Never delete it blindly.
	f, err := os.OpenFile(setup.Output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", errors.New("não foi possível reservar a saída; não sobrescrevemos configurações ou tentativas anteriores")
	}
	defer f.Close()
	if _, err = f.WriteString("{\"state\":\"creation_uncertain\",\"instruction\":\"Confira no Asaas antes de repetir. Arquivo não utilizável como configuração.\"}\n"); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	recoveryFile, err := os.OpenFile(setup.Output+".recovery", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", errors.New("recuperação já existe ou não pode ser gravada; nenhuma subconta foi criada nesta tentativa")
	}
	defer recoveryFile.Close()
	if err = replacePilotFile(recoveryFile, []byte("{\"state\":\"creation_uncertain\"}")); err != nil {
		return "", err
	}
	conn := Connection{ID: core.ID(), AcademyID: setup.AcademyID, Environment: setup.Environment, BaseURL: c.Connection.BaseURL, WebhookToken: core.Token() + core.Token()}
	callback := strings.TrimRight(setup.APIOrigin, "/") + "/v1/webhooks/asaas/" + conn.ID + "/pix"
	raw, _ := json.Marshal(in)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	body["webhooks"] = []map[string]any{{"name": "TatameMix Pix", "url": callback, "email": setup.WebhookEmail, "enabled": true, "interrupted": false, "apiVersion": 3, "authToken": conn.WebhookToken, "sendType": "SEQUENTIALLY", "events": []string{"PAYMENT_RECEIVED", "PAYMENT_CONFIRMED", "PAYMENT_REFUNDED"}}}
	var response json.RawMessage
	if err = c.request(ctx, "POST", "/accounts", body, &response); err != nil {
		return "", fmt.Errorf("criação não confirmada (%w); preserve a saída e confira as subcontas no Asaas antes de qualquer nova tentativa", err)
	}
	// Save the only-returned API key before interpreting the response.
	recovery, _ := json.Marshal(map[string]any{"state": "created_needs_configuration", "connection": conn, "provider_response": response})
	err = replacePilotFile(recoveryFile, recovery)
	if err != nil {
		return "", errors.New("falha ao gravar recuperação; NÃO repita a criação: confira a subconta com o Asaas")
	}
	var account struct {
		ID       string `json:"id"`
		APIKey   string `json:"apiKey"`
		WalletID string `json:"walletId"`
	}
	if err = json.Unmarshal(response, &account); err != nil || account.ID == "" || len(account.APIKey) < 20 || account.WalletID == "" {
		return "", errors.New("subconta criada, mas retorno incompleto; resposta preservada na saída privada; NÃO repita a criação")
	}
	conn.APIKey = account.APIKey
	// Extra metadata is ignored by payments.Load, while preserving account IDs.
	entry := struct {
		Connection
		AccountID string `json:"asaas_account_id"`
		WalletID  string `json:"wallet_id"`
	}{conn, account.ID, account.WalletID}
	result, _ := json.MarshalIndent([]any{entry}, "", "  ")
	if err = replacePilotFile(f, result); err != nil {
		return "", errors.New("falha na configuração final; preserve a saída e não repita a criação")
	}
	return callback, nil
}

func replacePilotFile(f *os.File, content []byte) error {
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	if _, err := f.Write(content); err != nil {
		return err
	}
	if err := f.Truncate(int64(len(content))); err != nil {
		return err
	}
	return f.Sync()
}

type PilotPaymentReport struct {
	PaymentID   string `json:"payment_id"`
	Environment string `json:"environment"`
	Status      string `json:"status"`
	BillingType string `json:"billing_type"`
	GrossCents  int64  `json:"gross_cents"`
	NetCents    *int64 `json:"net_cents"`
	FeeCents    *int64 `json:"fee_cents"`
	Conclusion  string `json:"conclusion"`
}

func (c Asaas) InspectPilotPayment(ctx context.Context, id string) (PilotPaymentReport, error) {
	if id == "" {
		return PilotPaymentReport{}, errors.New("informe payment-id")
	}
	p, err := c.get(ctx, id)
	if err != nil {
		return PilotPaymentReport{}, err
	}
	return pilotReport(c.Connection.Environment, p)
}

func pilotReport(environment string, p Payment) (PilotPaymentReport, error) {
	gross, err := billing.Cents(p.Value.String())
	if err != nil || gross < 0 {
		return PilotPaymentReport{}, errors.New("valor bruto inválido no retorno do Asaas")
	}
	r := PilotPaymentReport{PaymentID: p.ID, Environment: environment, Status: p.Status, BillingType: p.BillingType, GrossCents: gross, Conclusion: "não comprovado"}
	if p.NetValue.String() == "" {
		r.Conclusion = "valor líquido não informado"
		return r, nil
	}
	net, err := billing.Cents(p.NetValue.String())
	if err != nil || net < 0 || net > gross {
		return r, errors.New("valor líquido divergente; confira no extrato")
	}
	fee := gross - net
	r.NetCents, r.FeeCents = &net, &fee
	if environment != "production" {
		r.Conclusion = "sandbox: não comprova tarifas de produção"
	} else if p.BillingType != "PIX" || p.Deleted || p.Status != "RECEIVED" {
		r.Conclusion = "aguarde Pix recebido; confirmação não comprova saldo disponível"
	} else if fee == 0 {
		r.Conclusion = "Pix recebido com líquido integral nesta cobrança; confira também o extrato por débitos separados"
	} else {
		r.Conclusion = "Pix recebido com desconto de tarifa"
	}
	return r, nil
}
