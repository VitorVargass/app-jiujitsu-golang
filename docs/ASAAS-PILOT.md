# Piloto Asaas: uma academia, subconta e Pix

Implementação em 26/11/2026. Este é um piloto **assistido pelo operador**, não o
cadastro automático de recebedores dentro do app. A ferramenta cria uma subconta
com webhook e produz o arquivo consumido pelo fluxo Pix existente. Não altera
contratos, assinatura do software, preços, histórico ou conexão InfinitePay.

## O que está disponível

- `go run ./cmd/asaas-pilot create-subaccount`: cria uma subconta por API e salva
  suas credenciais no arquivo privado de configuração. Não emite cobranças.
- `go run ./cmd/asaas-pilot inspect-payment`: consulta uma cobrança usando a
  chave da própria subconta e mostra valor bruto, líquido e diferença em centavos.
- A API existente emite o Pix da mensalidade, recebe os avisos autenticados e
  consulta o Asaas antes da baixa. O reconciliador também confere os recebimentos.
- Nenhuma tarifa é alterada pelo piloto; não é configurada comissão/split.

## Antes de executar

1. Use primeiro uma conta **Sandbox**, separada da conta real. A aprovação da
   conta principal real não confirma habilitação BaaS. Confira as condições e
   limites da operação com o Asaas antes de produção.
2. Escolha uma academia piloto já cadastrada e copie seu UUID. Use uma academia
   sem conexão InfinitePay: uma conexão InfinitePay atual tem prioridade nas
   rotas existentes. Não apague nem substitua conexões reais para fazer o teste.
3. Prepare um backend de homologação com HTTPS público, banco isolado e sem
   credenciais de produção. O webhook precisa chegar diretamente à API, não
   somente ao frontend Vercel. Um endereço localhost não é alcançável pelo Asaas.
4. Configure `ASAAS_PILOT_PARENT_KEY` no ambiente do terminal/cofre **fora do chat,
   do Git e dos argumentos de linha de comando**. A ferramenta não lê `.env`
   automaticamente. A chave deve corresponder ao ambiente escolhido.
5. Copie `backend/asaas-pilot-account.example.json` para
   `backend/asaas-pilot-account.private.json` e preencha dados de titular autorizado.
   O exemplo contém marcadores que a ferramenta recusa. Para pessoa física,
   remova `companyType` e `taxRegime`, informe CPF e `birthDate` no formato
   `YYYY-MM-DD`. Para PJ, use os dados e o tipo reais da empresa.

Os arquivos privados contêm dados pessoais e chaves **não cifradas**, como o
arquivo Asaas legado do projeto. Armazene em diretório acessível somente ao
operador/serviço (no Windows, confira ACLs; modo 0600 não configura ACL Windows).
Em hospedagem, use arquivo secreto montado pelo cofre. As regras de gitignore
protegem os nomes padrão, não qualquer nome que o operador invente.

## Criar no sandbox

Execute no diretório `backend`, substituindo UUID, origem e email:

```powershell
go run ./cmd/asaas-pilot create-subaccount -academy UUID_DA_ACADEMIA -input asaas-pilot-account.private.json -output asaas-connections.private.json -api-origin https://api-homologacao.example.com -webhook-email operacao@example.com
```

O padrão é `sandbox`. A ferramenta verifica se já existe subconta com o documento
na conta-pai, reserva arquivos exclusivos antes da criação e faz **um único POST**.
Não sobrescreve uma configuração existente. A resposta com a chave retornada
uma única vez é preservada também em `asaas-connections.private.json.recovery`.

Em timeout/erro, **não apague o arquivo e não execute novamente com outro nome**:
a conta pode ter sido criada e tarifada. Confira `Parceiros > Subcontas` ou
`GET /v3/accounts?cpfCnpj=...` no Asaas. Se a conta foi criada e a resposta se
perdeu, solicite orientação para recuperação/gestão da chave; não crie outra.
O arquivo marcado `creation_uncertain` não é uma configuração válida da API.

Conclua ativação, documentos e aprovação pelo fluxo disponibilizado pelo Asaas.
O comando de criação, sozinho, não comprova aprovação nem titularidade.

## Ligar ao Pix existente

Configure no ambiente **do backend de homologação**:

```dotenv
ASAAS_CONNECTIONS_FILE=asaas-connections.private.json
```

O caminho é relativo ao diretório de execução da API. Reinicie a API.
O arquivo gerado contém somente a academia piloto. Se já houver conexões Asaas,
o operador deve adicionar a nova entrada a uma cópia privada da lista existente,
preservando IDs, chaves e webhooks antigos, em vez de substituir a configuração.
Não aponte a produção para um arquivo contendo somente o piloto.

No app, abra uma mensalidade do aluno dessa academia e use **Pagar/Pix**.
O endpoint já existente é:

```text
POST /v1/academies/{academy}/invoices/{invoice}/pix
POST /v1/webhooks/asaas/{connection}/pix
```

Confirme o caminho das academias no OpenAPI da sua versão se usar uma ferramenta
HTTP. O endpoint exige login de gestor ou aluno titular autorizado; não há rota
pública de criação de cobranças. As regras vigentes de assinatura e acesso
continuam aplicáveis. Não há cobrança automática no comando de cadastro.

No sandbox, simule o recebimento pelo mecanismo oferecido pelo Asaas e confirme
que a mensalidade foi baixada. Isso testa o fluxo, **não a gratuidade real**.

## Conferir o líquido

Obtenha no Asaas o ID `pay_...` da cobrança. Configure
`ASAAS_PILOT_ACCOUNT_KEY` com a chave **da subconta**, não a chave da conta-pai:

```powershell
go run ./cmd/asaas-pilot inspect-payment -payment-id pay_EXEMPLO
```

O relatório não imprime chave, CPF ou payload completo do provedor. Valores são
centavos inteiros; líquido ausente não é tratado como zero tarifa. No sandbox a
conclusão sempre avisa que o teste não comprova tarifas de produção.

## Piloto real, depois da homologação

A criação em produção exige `-environment production -confirm-production` e a
chave do ambiente real. Esse comando cria uma conta real e pode gerar os R$12,90
da tabela da conta-pai; não foi executado durante o desenvolvimento. A conta-pai
paga a tarifa de criação. Repassar o custo à academia é uma decisão comercial
separada, não uma opção automática deste comando.

Use nova configuração privada e ambiente isolado/apropriado; nunca misture os
IDs ou chaves do sandbox com produção. Gere uma mensalidade piloto pequena,
dentro do mínimo aceito e autorizada pelos titulares. Pague de outra conta como
aluno e consulte:

```powershell
go run ./cmd/asaas-pilot inspect-payment -environment production -payment-id pay_EXEMPLO
```

Critérios para concluir o teste:

- cobrança Pix com status `RECEIVED`;
- bruto e líquido iguais (ex.: 1000 e 1000 para R$10,00);
- extrato da subconta sem débito separado de tarifa ligado à operação;
- confirmação automática da mensalidade na TatameMix, sem baixa manual;
- repetir consulta/webhook sem duplicar o recebimento;
- tarifa e eventual validade promocional conferidas para **essa subconta**.

Não confunda crédito integral no Asaas com transferência gratuita ao banco
externo. O repasse bancário é outro teste, não realizado automaticamente pelo
piloto. Um resultado gratuito hoje não garante gratuidade permanente.

## Limites desta entrega

Não há tela para cadastro automático de subcontas, upload de documentos,
configuração de repasse ou pagamento por cartão Asaas nesta etapa. A tela antiga
de Recebimentos ainda pertence à InfinitePay; o arquivo Asaas habilita o Pix na
mensalidade da academia piloto. Não configure outra conexão por essa tela.
O relatório é uma consulta pontual: não grava conciliação de tarifas no banco.

## Documentação oficial consultada

- https://docs.asaas.com/reference/criar-subconta
- https://docs.asaas.com/reference/listar-subcontas
- https://docs.asaas.com/docs/criacao-de-subcontas
- https://docs.asaas.com/docs/criar-novo-webhook-pela-api
- https://docs.asaas.com/reference/recuperar-uma-unica-cobranca
- https://docs.asaas.com/docs/webhook-para-cobrancas
