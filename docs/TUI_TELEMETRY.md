# Telemetria da TUI

A statusline mostra velocidade de geração, contexto, nível de effort, branch e diretório. O recibo de cada chamada mostra o modelo, o total de tokens e o custo. Os totais usam o separador de milhar do idioma ativo: pt-BR usa ponto (`12.635 tok`) e os demais idiomas (en, ja, ko, zh-CN) usam vírgula (`12,635 tok`). `/usage` mantém o detalhamento por chamada e conta.

## Contexto

Um `context_length` positivo recebido pelo discovery do provedor ativo tem prioridade. Quando o catálogo QG não fornece esse valor, a TUI aplica a política de fallback documentada abaixo, autorizada para o QG.

| ID do modelo QG | Fallback em tokens |
| --- | ---: |
| `grok-4.7` | 500.000 |
| Demais modelos QG | 1.000.000 |

A statusline mostra `(fallback/docs)` quando usa essa política. O painel `/usage` apresenta o valor da janela sem esse sufixo. Esses limites são referências locais de exibição, não valores live nem garantia da API. Não alteram o planejamento ou a compactação de contexto. Outros provedores sem informação continuam com contexto desconhecido.

O uso da janela considera os tokens de entrada medidos na chamada mais recente do mesmo modelo, incluindo cache uma única vez. Sem essa medição ou sem janela conhecida, a linha fica oculta. O relatório da conta não separa tokens por modelo nem informa custo; por isso o painel não calcula um gasto agregado usando o preço do modelo atual.

## Velocidade

`tk/s` usa tokens de saída reais reportados pelo provedor, divididos pelo tempo de streaming observado desde o primeiro conteúdo, reasoning ou argumento de ferramenta. O denominador tem piso de um segundo. Tokens de entrada e cache não entram na velocidade. Snapshots cumulativos substituem a medição anterior, sem somar chamadas nem gerar cobranças adicionais.

A velocidade só atualiza quando o provedor envia um snapshot de uso. Se ele envia uso apenas no fim, a taxa aparece apenas no fim. Sem tokens de saída ou duração mensurável, a taxa fica oculta. A TUI não deduz velocidade de caracteres ou chunks. Uma nova chamada limpa a medição anterior; retomar uma sessão não recria velocidade histórica.

## Effort

Um nível escolhido pelo usuário é uma preferência local. Um default anunciado pelo discovery aparece com `(API)`. Sem escolha ou default conhecido, a statusline mostra `n/d`.

A opção `auto` omite `reasoning_effort` na requisição; nas flags `-r` e `--reasoning-effort`, `none` vale o mesmo que `auto`. Os níveis oferecidos para um modelo seguem uma regra só, a mesma no TUI, em `qg exec`, em `qg acp` e na saída `--json` de `qg models`:

1. os níveis que a API informa para o modelo (`reasoning_efforts` ou `supported_reasoning_levels`); uma lista vazia informada pela API quer dizer que o modelo não aceita nível;
2. os níveis declarados no catálogo embutido;
3. no QG, os níveis conhecidos pelo nome do modelo (DeepSeek: `low`, `high` e `max`);
4. no QG, para modelo que anuncia reasoning sem níveis conhecidos: `low`, `medium`, `high`, `xhigh` e `max`. O modelo anuncia reasoning com `capabilities.reasoning`, com `reasoning: true` ou com `reasoning`, `reasoning_effort` ou `include_reasoning` em `supported_parameters`.

Fora do QG valem só os passos 1 e 2. O nível escolhido é o que vai em `reasoning_effort`. Um nível fora da lista do modelo é trocado pelo default do modelo, ou pelo primeiro da lista, com aviso; num modelo sem níveis, o nível é ignorado com aviso. Em `qg exec` e no TUI, um modelo que nem o catálogo nem a API conhecem recebe o nível pedido como veio; um modelo conhecido sem níveis não recebe o campo.

`qg exec` aceita `-r <nível>`, `--reasoning-effort <nível>` e `--reasoning-effort=<nível>`. `qg --reasoning-effort <nível>` abre o TUI com esse nível. No TUI, o nível pedido na flag, salvo na sessão ou escolhido com `/effort` fica guardado como preferência. Ao enviar uma mensagem, o TUI aplica a regra sobre o modelo atual e a lista de modelos da API que já chegou, e todas as requisições daquele turno levam o nível obtido nesse momento. Antes do envio, a statusline, `/effort` e o resumo de `/model` mostram como atual o nível que vai na requisição. Se a lista de modelos muda depois do envio, a tela já mostra o nível novo, e o turno em andamento continua com o nível que capturou. O pedido que gera o título da sessão fica fora dessa garantia: ele usa o menor nível oferecido pelo modelo. Quando a regra troca ou ignora a preferência, o TUI avisa uma vez por mudança, inclusive depois de retomar uma sessão. A retomada guarda a preferência salva na sessão, e o resultado não depende de a lista de modelos da API chegar antes ou depois da retomada. Na retomada, o nível da flag vale no lugar do nível salvo na sessão. Só trocar de modelo com `/model` ou `/providers` apaga uma preferência que o modelo novo não oferece, inclusive quando o modelo novo veio só da lista da API e não aceita nível, e a flag deixa de valer quando você escolhe um nível ou troca de modelo. `qg acp` anuncia o nível de cada sessão na opção `thought_level` (categoria `thought_level`), com `auto` e os níveis do modelo atual; o valor ignora maiúsculas e espaços. Antes de aceitar um nível e antes de cada turno, o qg busca de novo a lista de modelos da API quando ela está vazia ou tem mais de 5 minutos. Cada turno captura o modelo e o nível juntos no início e aplica a regra acima sobre a lista atual: um nível que o modelo deixou de oferecer é trocado pelo substituto, com aviso uma vez por mudança, e a escolha fica guardada. Uma troca feita durante o turno vale a partir do próximo. A troca para um modelo que não tem o nível escolhido volta a opção para `auto`.

## Permissões

`qg --yolo` abre a TUI no mesmo modo inseguro que `qg --dangerously-skip-permissions`. O atalho também funciona no `qg exec`. O nome antigo `--skip-permissions-unsafe` continua válido. Nenhuma das três formas pode ser combinada com `--plan`.

## Statusline customizável

Sem config, a statusline é a embutida. Em ids de campo, o layout padrão usa
`mode`, `effort`, `voice`, `background`, `goal`, `loop`, `branch` e `cwd` à
esquerda e `context` e `cache` à direita; os campos condicionais aparecem só
quando existem e cabem, e `update` aparece como aviso de atualização.
Com `statusline` na config, o usuário escolhe os campos, a ordem e o lado (até
3 linhas), e pode apontar um comando externo cuja saída vira linhas do rodapé.
`/statusline` mostra o estado, `/statusline <pedido>` pede ao modelo para
montar uma nova (sempre com prévia: Enter aplica, Esc cancela). Pedidos para
adicionar, tirar ou trocar campos partem do layout atual. Para voltar ao
padrão, use `/statusline reset` (também `padrão`, `padrao` ou `default`) ou
peça em texto, por exemplo `/statusline volte ao padrão`; a prévia mostra o
layout original antes de aplicar. Depois de aplicar uma statusline nova, a
mensagem de confirmação lembra como reverter.

```json
{
  "statusline": {
    "lines": [{ "left": ["mode", "effort"], "right": ["context", "branch"] }],
    "separator": " │ ",
    "command": { "command": "meu-statusline" },
    "timeoutMs": 2000,
    "refreshMs": 5000
  }
}
```

Campos (ids estáveis, em inglês): `mode`, `effort`, `voice`,
`background`, `goal`, `loop`, `context`, `branch`, `update`, `cwd`, `cache`
(taxa de acerto do prompt-cache da sessão: `cache —` antes da 1ª chamada), `model`,
`speed`, `cost` (total da
sessão em R$, só chamadas precificadas em BRL), `time` (duração da sessão).
Ids desconhecidos são ignorados com aviso.

O layout (`lines`, `separator`) pode vir do projeto (`.qg/config.json`); o
`command` vale SÓ na config do usuário — projeto com comando é ignorado com
aviso. `timeoutMs` padrão 2000, `refreshMs` padrão 5000 (mínimo 1000); além do
intervalo, o comando re-roda ao fim de cada chamada. O intervalo conta a
partir do início da última execução, qualquer que tenha sido a causa.
Aplicar pelo `/statusline` reinicia a cadência na hora.

O comando recebe no stdin um JSON só com fatos de exibição (nunca chaves ou
credenciais) e roda com ambiente reduzido (sem `QG_*`, sem variáveis de
credencial). As chaves estão SEMPRE presentes; valor desconhecido é null:

```json
{
  "session_id": "abc123", "cwd": "/repo", "model": "muse-spark-1.3",
  "provider": "qg", "effort": "high",
  "context": { "used": 161000, "window": 1000000, "pct": 16 },
  "cache": { "hit_pct": 75 },
  "cost_brl": 0.12, "branch": "main", "version": "0.9.0", "width": 120
}
```

`cache.hit_pct` usa a escala 0–100 de `context.pct` e é null antes da 1ª
chamada (nunca um zero falso).

A saída (stdout, até 3 linhas) aceita cores ANSI SGR; o resto dos escapes é
removido. Com saída ou erro, o script ocupa 1 linha garantida: com 3 linhas
de campos, a última cede o lugar. A execução é assíncrona (nunca bloqueia o
View), com no máximo uma em voo; timeout mata e mantém o último valor bom
com marca discreta. Scripts
aprovados pelo `/statusline` moram em `<config>/qg/statusline/`; o staging
(`<config>/qg/statusline/staging/`) é descartado ao cancelar.
