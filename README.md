<p align="center">
  <img src="docs/assets/quebragalho-git.png" alt="Quebra-Galho" width="900">
</p>

# Quebra-Galho

**Democratizando o acesso à IA.**

O QG é uma ajuda para programar direto no terminal. Você pede o que precisa,
ele lê o projeto, propõe mudanças, edita arquivos e roda comandos. Você escolhe
o modelo e acompanha o que está acontecendo.

Dá para começar com uma pergunta simples:

```text
Me explica como este projeto funciona.
```

Ou pedir uma tarefa concreta:

```text
Encontre o motivo do teste que falhou e corrija o problema.
```

## Instalação

Pelo npm (Linux, macOS e Windows com Node 18+):

```bash
npm install -g @quebragalho/cli
qg
```

No Linux ou macOS, também dá pelo script:

```bash
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | bash
qg
```

No Windows, use o PowerShell:

```powershell
irm https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.ps1 | iex
qg
```

Se o PowerShell disser que o `qg.ps1` "não pode ser carregado porque a
execução de scripts foi desabilitada", use `qg.cmd` no lugar de `qg`
(ou rode pelo `cmd`), ou libere scripts locais com
`Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`.

Há binário nativo para ARM64, incluindo Windows. Para escolher uma versão
no Linux ou macOS, substitua `vX.Y.Z` pela versão desejada:

```bash
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | bash -s -- --version vX.Y.Z
```

Veja mais opções no [guia de instalação](docs/INSTALL.md).

## Atualizar

O qg avisa ao abrir quando sai versão nova. Dá para instalar na hora,
pular, ler o changelog ou sair.

```bash
qg upgrade
```

`qg update --check` só confere, sem instalar. Para desligar o aviso
automático, use `QG_NO_UPDATE_CHECK=1`. Detalhes no
[guia de atualização](docs/UPDATE.md).

## Primeiros passos

1. Abra o terminal na pasta do seu projeto e rode `qg`.
2. Na primeira abertura, entre com o navegador ou cole sua chave do Quebra Galho e escolha um modelo.
3. Escreva seu pedido e pressione Enter.

Para trocar ou cadastrar a chave depois, use `qg login` (ou `qg login --device`
para aprovar o acesso no navegador em vez de colar a chave). Se algo não funcionar,
`qg doctor` ajuda a conferir a configuração e a conexão.

### Login e chave

Se não houver login salvo, `qg` (ou `quebragalho`) abre uma tela de entrada que usa o
navegador: o CLI abre a página de aprovação, mostra o link e um código curto, e
depois de aprovar vai direto para a escolha do modelo e para o chat. Para colar uma
chave de API, use Tab nessa tela. Nas próximas vezes, `qg` abre direto no chat.

- `/logout` (dentro do TUI) ou `qg logout` remove a chave salva, qualquer chave inline
  e tokens OAuth antigos. O perfil é mantido. Se `QG_API_KEY` ou `QUEBRAGALHO_API_KEY`
  estiverem definidas, remova-as você mesmo para o logout valer.
- `--no-browser` (em `qg`, em `qg login --device` e em `qg login --oauth`) desativa a
  abertura automática do navegador, útil em SSH ou sem interface gráfica. O link e o
  código continuam sendo mostrados. Na abertura interativa, `QG_NO_BROWSER=1` tem o
  mesmo efeito.
- Para automação, não passe a chave como argumento (`--api-key`): ela ficaria no
  histórico do shell e na lista de processos. Para uma execução, use `QG_API_KEY`
  ou `QUEBRAGALHO_API_KEY` no ambiente. Para validar e salvar a chave, use a entrada
  padrão, por exemplo `printenv QG_API_KEY | qg login --api-key-stdin` no Linux/macOS
  ou `$env:QG_API_KEY | qg login --api-key-stdin` no PowerShell (ou pipe do seu
  gerente de senhas). `--api-key` ainda funciona por compatibilidade, mas mostra
  um aviso.
- Precedência da chave: chave inline do perfil (e uma chave passada só àquela
  execução de `qg exec`, por exemplo com `--api-key-stdin`) > `QG_API_KEY` /
  `QUEBRAGALHO_API_KEY` > chave salva.
- Outro endpoint compatível com OpenAI (proxy, OpenRouter, LiteLLM, Ollama):
  `qg login --base-url <url> --name <perfil> [--model <modelo>]`. A chave é conferida
  nesse endereço e guardada no cofre de credenciais (não no `config.json`) com o nome
  do perfil. A URL precisa ser https (http só para localhost e redes privadas) e não
  pode ter usuário:senha. A chave desse perfil nunca é enviada ao gateway do Quebra
  Galho, e `qg logout` não a remove.
- Login OAuth em endpoint próprio:
  `qg login --oauth <perfil> --base-url <url> [--model <modelo>] [--no-browser]` (PKCE,
  callback em 127.0.0.1). O cliente vem de `QG_OAUTH_<PERFIL>_CLIENT_ID`,
  `_AUTHORIZE_URL` e `_TOKEN_URL` (ou `_ISSUER_URL`), só no login. O token é conferido
  em `<url>/models`, guardado criptografado por padrão e vale só para essa URL: se o perfil passar
  a apontar para outro endereço (por exemplo por um `.qg/config.json` de projeto), o qg
  recusa usá-lo e pede novo login. Renova sozinho quando vence, a cada pedido (inclusive
  no meio de uma sessão longa), sem variáveis de ambiente; se o provedor recusar o token,
  o qg renova uma vez e repete o pedido.
  `qg logout` só mexe no perfil do Quebra Galho; `qg auth logout <perfil>` remove o login
  OAuth. `qg providers remove <perfil>` também apaga o login, e `qg providers rename
  <antigo> <novo>` leva o login para o nome novo (se já existir um login com esse nome,
  ele é mantido e o qg avisa).

### Conectar outros provedores

Além do Quebra Galho, o qg conecta vários provedores ao mesmo tempo, com a conta
(OAuth) ou com chave de API. Todos aparecem juntos no `/model`, e você troca de modelo
e de provedor quando quiser. No TUI, use `/connect`; no terminal, `qg providers connect
<catálogo>` (os ids estão em `qg providers catalog`). O provedor conectado passa a ficar
ativo.

- Login com a conta: `qg providers connect chatgpt` usa a assinatura do ChatGPT (o
  mesmo backend do Codex) e `qg providers connect google --oauth` usa a sua conta Google
  (Gemini pelo Code Assist). Antes do login o qg mostra um aviso: esse acesso foi feito
  para o app oficial do provedor, pode violar os termos de uso dele e há risco de a
  conta ser bloqueada ou banida; o uso é por sua conta e risco. No terminal ele pergunta
  `Continuar? [s/N]`; sem terminal interativo (scripts, CI) é preciso passar
  `--accept-risk`, senão nada acontece. `--no-browser` só mostra o link de autorização.
  O token fica criptografado, vale só para o endereço do provedor e é renovado sozinho;
  com `QG_OAUTH_STORAGE=file` (texto puro) o login é recusado.
- Claude (Anthropic) não tem login com a conta: a Anthropic bloqueia o uso da assinatura
  fora dos apps dela e mudou os termos de uso. O xAI também ainda não tem. Nesses casos,
  e em qualquer provedor sem login com a conta, o qg explica o motivo e segue com a
  chave de API.
- Chave de API: `qg providers connect openai` (ou `anthropic`, `google`, `openrouter`,
  `xai`, `groq`, `deepseek`, `mistral`) pede a chave sem mostrá-la; em scripts use
  `--api-key-stdin`. A chave é validada no provedor e guardada só no cofre de
  credenciais, nunca no `config.json`: se o cofre não estiver disponível (ou estiver em
  texto puro, `QG_CRED_STORAGE=file`), nada é salvo. Para outro endpoint compatível com
  OpenAI: `qg providers connect custom --base-url <url> --name <perfil> [--model <modelo>]`
  (https, ou http só para localhost e redes privadas).
- `qg providers list` (ou só `qg providers`) mostra cada perfil com o tipo de login
  (conta ou chave de API) e o estado: conectado, expirado, desconectado ou erro de
  vínculo. `qg providers disconnect <perfil>` apaga o login e a chave guardados; o
  perfil continua salvo e pode ser conectado de novo. No TUI, `/providers` mostra o
  mesmo painel.

## No dia a dia

| Comando | Para quê |
| --- | --- |
| `/model` | Escolher outro modelo. |
| `/mega-brain` | Ativar o modo experimental que roda a suíte do projeto após cada edição; o resultado é evidência extra e a conferência final continua. Use `/mega-brain off` para desativar. |
| `/effort` | Ajustar a preferência de esforço do modelo. |
| `/usage` | Ver tokens, contexto, custo e dados da conta. |
| `/plan` | Planejar uma mudança antes de executá-la. |
| `/resume` | Continuar uma conversa salva. |
| `/new` | Começar outra conversa, mantendo a anterior salva. |
| `/permissions` | Conferir as permissões da sessão. |
| `/help` | Ver os outros comandos. |

Também dá para anexar imagens e documentos com `/image <arquivo>` ou arrastando
o arquivo para o terminal: PDF, DOCX e XLSX têm o texto extraído e entram como
`[Doc #N]` na próxima mensagem.

Para voltar a uma conversa depois de fechar o terminal, anote o id mostrado
na saída (`Para continuar: qg --continue <id>`):

```bash
qg --continue            # sessão mais recente desta pasta
qg --continue <id>       # aquela sessão (-c é o atalho)
qg --resume              # escolhe numa lista (igual a /resume sem id)
qg --resume <id>         # aquela sessão
```

O retorno volta exatamente aonde estava: a conversa, o modelo e o esforço
são restaurados e o turno seguinte continua do histórico real, sem resumo.

Para retomar em outro modelo, junte `-m` (`qg -m <modelo> --continue <id>`):
o modelo pedido vence o gravado na sessão, e o qg avisa da troca ao abrir.

Nos painéis de modelo e esforço, Enter salva a escolha como padrão, `s` aplica
só na sessão e Esc cancela. Use Shift+Tab para alternar o modo de permissão.

Também dá para fazer um pedido sem abrir a interface:

```bash
qg exec "Explique os testes deste projeto"
```

`qg models` lista os modelos disponíveis. `qg --help` mostra os comandos do
terminal, incluindo as opções para usar o QG em scripts.

## Veja funcionando

Capturas do qg 0.0.14 num terminal comum. Tokens e custos variam conforme
o modelo e o pedido.

**Ajuda no terminal**

Os comandos do qg sem sair do shell.

![Comandos do QG no terminal](docs/assets/demo-help.png)

**Tela inicial**

A entrada do qg na pasta do projeto.

![Tela inicial do Quebra-Galho](docs/assets/demo-inicio.png)

**Escolha de modelo**

O painel de modelos em português.

![Painel de modelos do QG](docs/assets/demo-model.png)

**Preferência de esforço**

O painel de esforço em português.

![Painel de esforço do QG](docs/assets/demo-effort.png)

**Uso da sessão**

Tokens, contexto e custo da sessão.

![Tokens e custo no painel de uso](docs/assets/demo-usage.png)

**Uma conversa curta**

Uma resposta do qg com o recibo da chamada.

![Resposta do QG com tokens e custo por chamada](docs/assets/demo-sessao.png)

**Pedido de permissão**

O qg pede antes de alterar arquivos ou rodar comandos.

![Pedido de permissão em português](docs/assets/demo-permissao.png)

A velocidade aparece em `tk/s` quando há medição real. O total de tokens fica
no recibo, ao lado do custo. Na statusline, quando o contexto usa uma referência local,
aparece a indicação `fallback/docs`. Os detalhes estão no
[guia de telemetria da interface](docs/TUI_TELEMETRY.md).

## Segurança

O QG pode alterar arquivos e executar comandos. Revise os pedidos de permissão
e confira as mudanças antes de incorporá-las ao seu projeto.

- Cada sistema isola os comandos do agente: Seatbelt no macOS, bwrap no Linux
  e o ambiente isolado do Windows. `qg doctor` confere se o isolamento está ativo.
- Use `/permissions` para entender o que a sessão pode fazer.
- Para permitir escrita em outra pasta, use `--add-dir <pasta>` ou `/add-dir <pasta>`.
- `--dangerously-skip-permissions` ativa o modo inseguro, dispensa aprovações e
  pode desativar proteções do ambiente. O nome antigo, `--skip-permissions-unsafe`,
  continua funcionando como alias.
- Não inclua chaves de API em mensagens, capturas de tela ou arquivos do projeto.

As conversas ficam salvas localmente. O conteúdo necessário para responder ao
pedido é enviado ao modelo que você escolheu. Para relatar uma falha de
segurança, siga [SECURITY.md](SECURITY.md).

## Quer ir além?

- [Instalar e atualizar](docs/INSTALL.md)
- [O que mudou em cada versão](CHANGELOG.md)
- [Mudar o tema](docs/THEMES.md)
- [Adicionar skills, ferramentas e integrações](docs/EXTENDING.md)
- [Usar o QG no seu código (SDK TypeScript e Python)](sdk/README.md)
- [Pedir ajuda](SUPPORT.md)
- [Contribuir com o projeto](CONTRIBUTING.md)

<p align="center">
  <img src="docs/assets/mascote_qg.png" alt="Mascote do Quebra-Galho" width="130">
</p>

Distribuído sob a [licença MIT](LICENSE).
