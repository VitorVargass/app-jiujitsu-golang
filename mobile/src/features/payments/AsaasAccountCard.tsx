import { useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Button, Card, Field, Heading, Label, Notice } from "../../components/ui";
import { api, academyPath } from "../../services/api";
import { queryClient } from "../../services/session";

const fields = [
  ["name", "Razão social"], ["email", "E-mail do titular"],
  ["cpfCnpj", "CNPJ (somente números)"], ["companyType", "Tipo: MEI, LIMITED, INDIVIDUAL ou ASSOCIATION"],
  ["mobilePhone", "Celular com DDD"], ["incomeValue", "Faturamento mensal estimado em reais"],
  ["address", "Logradouro"], ["addressNumber", "Número"],
  ["province", "Bairro"], ["postalCode", "CEP (somente números)"],
] as const;

export function AsaasAccountCard({ academy }: { academy: string }) {
  const [data, setData] = useState<Record<string, string>>({ companyType: "MEI" });
  const [confirm, setConfirm] = useState(false);
  const status = useQuery({
    queryKey: ["asaas-account", academy],
    queryFn: () => api<{ state: string; available: boolean }>(academyPath(academy, "/asaas-account")),
  });
  const create = useMutation({
    mutationFn: () => api(academyPath(academy, "/asaas-account"), {
      method: "POST",
      body: { ...data, incomeValue: Number(data.incomeValue?.replace(",", ".")), accept_creation_fee: true },
    }),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["asaas-account", academy] });
      void queryClient.invalidateQueries({ queryKey: ["bank", academy] });
      setConfirm(false);
    },
  });
  if (!status.data?.available) return null;
  const started = status.data.state !== "not_started";
  return <Card>
    <Heading>Recebimentos Asaas</Heading>
    <Label>Cadastre a conta de recebimento da sua academia. O titular deverá concluir a ativação e os documentos exigidos pelo Asaas.</Label>
    {started ? <Notice message={status.data.state === "configured"
      ? "Subconta cadastrada. Conclua a aprovação no Asaas antes de receber. O cadastro não comprova isenção de tarifas."
      : "Cadastro em conferência. Contate o suporte da TatameMix; não tente criar outra conta."} /> : <>
      {fields.map(([key, label]) => <Field key={key} label={label} value={data[key] || ""}
        onChangeText={(value) => { setData((old) => ({ ...old, [key]: value })); setConfirm(false); }} />)}
      <Label>Há tarifa de criação, cobrada pelo Asaas da TatameMix. Confira com o responsável pelo seu contrato se esse custo será repassado à academia. Tarifas dos pagamentos são separadas.</Label>
      {confirm ? <>
        <Notice message="Ao confirmar, você autoriza criar uma subconta com esses dados e a tarifa de cadastro acordada. Em produção, esta operação é real." />
        <Button disabled={create.isPending} onPress={() => create.mutate()}>Confirmar cadastro da subconta</Button>
        <Button secondary disabled={create.isPending} onPress={() => setConfirm(false)}>Voltar</Button>
      </> : <Button onPress={() => setConfirm(true)} disabled={fields.some(([key]) => !data[key]?.trim())}>Revisar ativação de recebimentos</Button>}
    </>}
    {create.error ? <Notice message={create.error.message} /> : null}
  </Card>;
}
