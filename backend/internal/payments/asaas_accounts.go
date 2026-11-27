package payments

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/mail"
	"os"
	"strings"
	"tatame/backend/internal/billing"
	"tatame/backend/internal/config"
	"tatame/backend/internal/core"
	"time"
)

func asaasCipher() (*InfinitePay, error) {
	key, e := base64.StdEncoding.DecodeString(os.Getenv("PAYMENTS_MASTER_KEY"))
	if e != nil || len(key) != 32 {
		return nil, errors.New("PAYMENTS_MASTER_KEY não configurada")
	}
	return &InfinitePay{Key: key}, nil
}

// Database connections are resolved per operation, across replicas, without
// mutating the immutable legacy maps shared by concurrent requests.
func (m *Manager) asaasClient(ctx context.Context, a string) (Asaas, bool) {
	if m.Repo.DB != nil {
		var id string
		var encrypted []byte
		err := m.Repo.DB.QueryRow(ctx, "SELECT id,encrypted_connection FROM asaas_connections WHERE academy_id=$1 AND state='configured'", a).Scan(&id, &encrypted)
		if err == nil {
			cipher, e := asaasCipher()
			if e != nil {
				return Asaas{}, false
			}
			raw, e := cipher.open("asaas:"+a, id, encrypted)
			if e != nil {
				return Asaas{}, false
			}
			var conn Connection
			if json.Unmarshal([]byte(raw), &conn) != nil {
				return Asaas{}, false
			}
			return Asaas{Connection: conn, HTTP: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}, true
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Asaas{}, false
		}
	}
	c, ok := m.Clients[a]
	return c, ok
}

func (m *Manager) asaasWebhookConnection(ctx context.Context, id string) (Connection, bool) {
	if m.Repo.DB != nil {
		var a string
		err := m.Repo.DB.QueryRow(ctx, "SELECT academy_id FROM asaas_connections WHERE id=$1 AND state='configured'", id).Scan(&a)
		if err == nil {
			c, ok := m.asaasClient(ctx, a)
			return c.Connection, ok
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Connection{}, false
		}
	}
	c, ok := m.Connections[id]
	return c, ok
}

func (h Handler) CreateAsaasAccount(w http.ResponseWriter, r *http.Request) {
	a := r.PathValue("academy")
	if _, e := h.Manager.Access.Require(r.Context(), a, "admin"); e != nil {
		core.Fail(w, e)
		return
	}
	fail := func(code int, msg string) { core.Fail(w, core.E(code, "asaas_account", msg)) }
	if os.Getenv("ASAAS_ACCOUNTS_ENABLED") != "true" {
		fail(503, "Cadastro Asaas ainda não habilitado pelo operador.")
		return
	}
	cipher, e := asaasCipher()
	if e != nil {
		fail(503, "Proteção de credenciais não configurada.")
		return
	}
	env := os.Getenv("ASAAS_ENVIRONMENT")
	if env == "" {
		env = "sandbox"
	}
	parent, e := PilotClient(env, os.Getenv("ASAAS_PILOT_PARENT_KEY"))
	if e != nil {
		fail(503, "Credenciais Asaas não configuradas.")
		return
	}
	_, origin, e := config.PaymentOrigins()
	if e != nil || origin == "" {
		fail(503, "Origem HTTPS da API não configurada.")
		return
	}
	email := os.Getenv("ASAAS_WEBHOOK_EMAIL")
	if email == "" {
		fail(503, "Email operacional do Asaas não configurado.")
		return
	}
	var input struct {
		PilotAccountInput
		AcceptCreationFee bool `json:"accept_creation_fee"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || !input.AcceptCreationFee {
		fail(422, "Preencha o cadastro e aceite a tarifa de criação informada pelo operador.")
		return
	}
	if !validAccountInput(input.PilotAccountInput) {
		fail(422, "Confira documento, email, renda, telefone e endereço do titular.")
		return
	}
	if _, ok := h.Manager.Clients[a]; ok {
		fail(409, "Academia já possui conexão Asaas legada.")
		return
	}
	var other bool
	e = h.Manager.Repo.DB.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM payment_connections WHERE academy_id=$1 AND current)", a).Scan(&other)
	if e != nil {
		fail(503, "Não foi possível conferir as conexões.")
		return
	}
	if other {
		fail(409, "Academia já possui conexão InfinitePay; preserve os pagamentos antes de migrar.")
		return
	}
	// Reserve before the external mutation; never automatically retry an
	// uncertain account creation, even after process restart or lost response.
	id := core.ID()
	tag, e := h.Manager.Repo.DB.Exec(r.Context(), "INSERT INTO asaas_connections(id,academy_id,environment,state) VALUES($1,$2,$3,'creating') ON CONFLICT(academy_id) DO NOTHING", id, a, env)
	if e != nil {
		fail(503, "Não foi possível reservar o cadastro.")
		return
	}
	if tag.RowsAffected() != 1 {
		fail(409, "Cadastro já iniciado. Consulte a situação; não será criada outra subconta.")
		return
	}
	uncertain := func() {
		_, _ = h.Manager.Repo.DB.Exec(context.WithoutCancel(r.Context()), "UPDATE asaas_connections SET state='uncertain' WHERE id=$1", id)
	}
	var existing struct {
		Data []json.RawMessage `json:"data"`
	}
	if e = parent.request(r.Context(), "GET", "/accounts?cpfCnpj="+input.CPFCNPJ, nil, &existing); e != nil || len(existing.Data) > 0 {
		uncertain()
		fail(409, "Confira o cadastro com o operador: consulta indisponível ou subconta já existente.")
		return
	}
	conn := Connection{ID: id, AcademyID: a, Environment: env, BaseURL: parent.Connection.BaseURL, WebhookToken: core.Token() + core.Token()}
	raw, _ := json.Marshal(input.PilotAccountInput)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	body["webhooks"] = []map[string]any{{"name": "TatameMix Pix", "url": strings.TrimRight(origin, "/") + "/v1/webhooks/asaas/" + id + "/pix", "email": email, "enabled": true, "interrupted": false, "apiVersion": 3, "authToken": conn.WebhookToken, "sendType": "SEQUENTIALLY", "events": []string{"PAYMENT_RECEIVED", "PAYMENT_CONFIRMED", "PAYMENT_REFUNDED"}}}
	var response json.RawMessage
	if e = parent.request(r.Context(), "POST", "/accounts", body, &response); e != nil {
		uncertain()
		fail(503, "Criação não confirmada. O operador deve conferir no Asaas antes de qualquer nova tentativa.")
		return
	}
	saved, e := cipher.seal("asaas:"+a, id, string(response))
	if e != nil {
		uncertain()
		fail(503, "Resposta exige recuperação pelo operador.")
		return
	}
	// Persist the only-returned credential before interpreting the response.
	persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancelPersist()
	if _, e = h.Manager.Repo.DB.Exec(persistCtx, "UPDATE asaas_connections SET encrypted_response=$2,state='uncertain' WHERE id=$1", id, saved); e != nil {
		fail(503, "Falha ao salvar resposta. Não repita o cadastro; contate o operador.")
		return
	}
	var account struct {
		APIKey string `json:"apiKey"`
	}
	if json.Unmarshal(response, &account) != nil || len(account.APIKey) < 20 {
		fail(503, "Resposta incompleta preservada para conferência do operador.")
		return
	}
	conn.APIKey = account.APIKey
	raw, _ = json.Marshal(conn)
	encrypted, e := cipher.seal("asaas:"+a, id, string(raw))
	if e == nil {
		_, e = h.Manager.Repo.DB.Exec(persistCtx, "UPDATE asaas_connections SET encrypted_connection=$2,state='configured' WHERE id=$1", id, encrypted)
	}
	if e != nil {
		fail(503, "Subconta criada; configuração pendente de recuperação pelo operador.")
		return
	}
	core.Write(w, 201, map[string]any{"state": "configured", "message": "Subconta criada. Conclua a ativação e documentação solicitadas pelo Asaas antes de receber."})
}

func validAccountInput(in PilotAccountInput) bool {
	if _, e := mail.ParseAddress(in.Email); e != nil {
		return false
	}
	if !billing.ValidDocument(in.CPFCNPJ) {
		return false
	}
	if _, e := billing.Cents(in.IncomeValue.String()); e != nil {
		return false
	}
	if len(in.CPFCNPJ) == 11 {
		if _, e := time.Parse("2006-01-02", in.BirthDate); e != nil {
			return false
		}
	} else if in.CompanyType != "MEI" && in.CompanyType != "LIMITED" && in.CompanyType != "INDIVIDUAL" && in.CompanyType != "ASSOCIATION" {
		return false
	}
	for _, v := range []string{in.Name, in.Email, in.MobilePhone, in.IncomeValue.String(), in.Address, in.AddressNumber, in.Province, in.PostalCode} {
		if strings.TrimSpace(v) == "" {
			return false
		}
	}
	return true
}

func (h Handler) AsaasAccountStatus(w http.ResponseWriter, r *http.Request) {
	a := r.PathValue("academy")
	if _, e := h.Manager.Access.Require(r.Context(), a, "admin"); e != nil {
		core.Fail(w, e)
		return
	}
	state := "not_started"
	e := h.Manager.Repo.DB.QueryRow(r.Context(), "SELECT state FROM asaas_connections WHERE academy_id=$1", a).Scan(&state)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		core.Fail(w, bankUnavailable())
		return
	}
	available := os.Getenv("ASAAS_ACCOUNTS_ENABLED") == "true"
	core.Write(w, 200, map[string]any{"state": state, "available": available, "environment": os.Getenv("ASAAS_ENVIRONMENT")})
}
