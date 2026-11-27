# Cadastro Asaas com conexões no banco

Substitui o arquivo para novos cadastros. Configurações Asaas antigas continuam
legíveis, sem migração automática de chaves. Não remover arquivos antigos se
existirem cobranças vinculadas a eles.

## Configuração do backend na Azure

| Variável | Valor |
|---|---|
| `ASAAS_ACCOUNTS_ENABLED` | `true` para liberar o formulário |
| `ASAAS_ENVIRONMENT` | `production` ou `sandbox` (padrão) |
| `ASAAS_PILOT_PARENT_KEY` | Chave da conta principal, do ambiente escolhido |
| `PAYMENTS_MASTER_KEY` | Segredo existente: 32 bytes aleatórios em Base64. NÃO trocar se já houver conexões cifradas |
| `PAYMENTS_API_URL` | Origem HTTPS pública do backend, sem caminho |
| `ASAAS_WEBHOOK_EMAIL` | Email operacional para erros do webhook |

Não colocar os segredos em `EXPO_PUBLIC_*`, frontend, Dockerfile ou Git. Faça
backup seguro da chave mestra: perder a chave torna as conexões ilegíveis.
Novas academias não precisam de `ASAAS_CONNECTIONS_FILE`.

## Fluxo

Após publicar backend e frontend, em Mais > Recebimentos aparece o cadastro
Asaas quando habilitado. O formulário inicial é para PJ; o endpoint aceita PF
com `birthDate`. O titular informa os dados reais e confirma a criação com custo.
A tarifa é debitada da conta principal; eventual repasse comercial deve estar
combinado previamente com a academia. Não há comissão configurada pelo sistema.

`POST /v1/academies/{academy}/asaas-account` exige gestor e reserva a academia
antes de chamar o Asaas. A resposta externa e a conexão ficam cifradas com
AES-GCM, associadas à academia, provedor e ID da conexão. A API não devolve tokens.
O webhook é criado junto com a subconta. O fluxo Pix existente resolve a conexão
diretamente no banco, inclusive em réplicas e após reinício.

`GET /v1/academies/{academy}/asaas-account` mostra situação local, não aprovação
bancária. `configured` significa credenciais salvas, não KYC aprovado. Ativação
e documentos ainda são concluídos pelo fluxo disponibilizado pelo Asaas. Não há
upload de documentos ou consulta automática de aprovação nesta entrega.

Um cadastro `creating` ou `uncertain` bloqueia novas tentativas. Após falha ou
timeout, conferir no Asaas antes de recuperar a configuração. Não apagar a
reserva para repetir o POST: a subconta pode já ter sido criada e cobrada.
A resposta cifrada preservada permite recuperação pelo operador quando a chave
foi recebida mas a configuração final não foi concluída. Não foi criada uma
rota pública para expor essa recuperação.

Não criar Asaas em academia já conectada à InfinitePay: a migração de provedor
deve tratar as cobranças abertas separadamente. A assinatura do software mantém
sua integração e regras atuais; este cadastro trata mensalidades dos alunos.

## Publicação e validação pendentes

A migração aditiva 026 cria `asaas_connections` na inicialização da API. Fazer
backup antes de publicar. Nenhum deploy ou alteração de banco real foi realizado
nesta entrega. Testes Go, análise estática, TypeScript e lint não substituem
homologação com PostgreSQL isolado e teste ponta a ponta com o Asaas.
Cartões e transferências automáticas ainda não foram adicionados.
Uma cobrança Pix real precisa ser conferida por bruto/líquido e extrato para
comprovar as tarifas daquela subconta. O cadastro não promete Pix gratuito.
