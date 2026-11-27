// asaas-pilot prepares a single operator-assisted academy and audits real fees.
// It never creates a charge: use the existing authenticated invoice/Pix flow.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"tatame/backend/internal/payments"
	"time"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("uso: asaas-pilot create-subaccount|inspect-payment -help")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	environment := flags.String("environment", "sandbox", "sandbox ou production")
	switch args[0] {
	case "create-subaccount":
		academy := flags.String("academy", "", "UUID de uma academia piloto existente na TatameMix")
		input := flags.String("input", "", "arquivo JSON privado com dados reais/autorizados do titular")
		output := flags.String("output", "asaas-connections.json", "novo arquivo privado; nunca sobrescreve")
		origin := flags.String("api-origin", "", "origem HTTPS pública da API")
		email := flags.String("webhook-email", "", "email operacional para notificações do Asaas")
		confirm := flags.Bool("confirm-production", false, "confirma criação real e tarifa aplicável (R$12,90 no painel consultado)")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("argumentos adicionais não são aceitos")
		}
		f, err := os.Open(*input)
		if err != nil {
			return errors.New("não foi possível abrir o JSON de cadastro")
		}
		defer f.Close()
		dec := json.NewDecoder(io.LimitReader(f, 65537))
		dec.DisallowUnknownFields()
		var in payments.PilotAccountInput
		if err = dec.Decode(&in); err != nil {
			return errors.New("JSON de cadastro inválido; use o exemplo, sem campos adicionais")
		}
		var extra any
		if dec.Decode(&extra) != io.EOF {
			return errors.New("JSON de cadastro deve conter somente um objeto")
		}
		client, err := payments.PilotClient(*environment, os.Getenv("ASAAS_PILOT_PARENT_KEY"))
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		callback, err := client.CreatePilot(ctx, payments.PilotSetup{AcademyID: *academy, Environment: *environment, APIOrigin: *origin, WebhookEmail: *email, Output: *output, ConfirmProduction: *confirm}, in)
		if err != nil {
			return err
		}
		fmt.Println("Subconta criada. Credenciais gravadas somente no arquivo privado; nenhuma cobrança foi emitida.")
		fmt.Println("Webhook:", callback)
		fmt.Println("Conclua a ativação/documentação do titular. Configure ASAAS_CONNECTIONS_FILE no servidor e reinicie a API.")
		fmt.Println("Não use academia com conexão InfinitePay ativa. Este arquivo contém somente a academia piloto; preserve conexões anteriores.")
		return nil
	case "inspect-payment":
		id := flags.String("payment-id", "", "ID pay_... da cobrança na subconta")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("argumentos adicionais não são aceitos")
		}
		client, err := payments.PilotClient(*environment, os.Getenv("ASAAS_PILOT_ACCOUNT_KEY"))
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		report, err := client.InspectPilotPayment(ctx, *id)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	default:
		return errors.New("comando desconhecido; use create-subaccount ou inspect-payment")
	}
}
