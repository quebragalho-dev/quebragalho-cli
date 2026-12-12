# Changelog

O que mudou em cada versão do qg, contado em português simples para quem usa
o CLI. A versão mais nova está no topo.

## Não lançado

### Novidades

- Conecte vários provedores ao mesmo tempo e troque de modelo quando quiser: `qg providers connect <provedor>` no terminal ou `/connect` no TUI. Os modelos de todos os provedores conectados aparecem juntos no `/model`, e `/providers` mostra os provedores conectados.
- Login com a assinatura do ChatGPT (`qg providers connect chatgpt`) e com a conta Google para o Gemini (`qg providers connect google --oauth`). Antes do login o qg avisa que esse acesso pode violar os termos do provedor e que a conta pode ser bloqueada, e pede confirmação; sem terminal interativo é preciso passar `--accept-risk`. O token fica criptografado e é renovado sozinho.
- Provedores sem login com a conta explicam o motivo e seguem com a chave de API. É o caso do Claude, porque a Anthropic bloqueia o uso da assinatura fora dos apps dela, e do xAI.
- Chave de API para OpenAI, Anthropic, Google, OpenRouter, xAI, Groq, DeepSeek, Mistral e qualquer endpoint compatível com OpenAI (`qg providers connect custom --base-url <url>`): a chave é pedida sem aparecer na tela, validada no provedor e guardada só no cofre de credenciais. Se o cofre não estiver disponível, nada é salvo.
- `qg providers list` mostra o tipo de login (conta ou chave de API) e o estado de cada provedor (conectado, expirado, desconectado ou erro de vínculo), e `qg providers disconnect <perfil>` apaga o login e a chave mantendo o perfil.

### Mudanças

- Logins OAuth, inclusive os feitos com `qg login --oauth`, agora são renovados no próprio pedido quando vencem, também no meio de uma sessão longa; se o provedor recusar o token, o qg renova uma vez e repete o pedido.
- `qg doctor` não acusa mais como inválido o modelo de outros provedores só por ele não estar no registro do Quebra Galho: modelos conhecidos do provedor passam, e os demais geram um aviso.
- `qg providers connect` não precisa de `QG_OAUTH_ALLOW_PRESETS`: o login com a conta usa o cliente do provedor depois que você aceita o aviso de risco. A variável continua valendo só para `qg login --oauth`.

## 0.0.27 — 2026-12-11

### Novidades

- `qg login`, `qg setup` e `qg exec` aceitam `--api-key-stdin`, que lê a chave da primeira linha da entrada padrão sem mostrá-la na tela. Assim dá para trazer a chave de um cofre ou gerenciador de senhas sem colocá-la no comando.

### Correções

- `qg setup qg --api-key-env NOME --verify` passa a usar a chave da variável indicada na verificação; uma chave inválida continua sendo recusada com o mesmo erro.
- Com `--auto medium`, o `qg exec` passa a oferecer ao modelo as ferramentas de escrita e de shell dentro do projeto; a execução continua passando pelo isolamento e pelas permissões. O `tool_search` não anuncia mais como disponível uma ferramenta que a próxima rodada não poderia chamar.
- No Windows sem o setup do isolamento, o aviso inicial explica agora quando comandos de shell ficam bloqueados ou pedem aprovação, e o motivo mostrado ao modelo aponta o `qg sandbox setup` que falta.
- Com configuração vazia, `QG_API_KEY` no ambiente e `--model`, o `qg exec` não mostra mais o erro confuso de modelo que "pertence ao qg, não à openai"; agora orienta a configurar o provedor com `qg setup qg`.
- Comandos sugeridos pelo qg não incluem mais valores vindos do provedor que o terminal poderia executar.
- O plano mostrado por `qg providers setup` não sugere mais um comando inválido quando o modelo começa com `-`: ele passa a usar `--model=valor`, aceito pelo próprio `qg providers add`.
- O onboarding de provedores não pede mais uma chave nova quando o perfil já marca que a chave está guardada no cofre de credenciais.
- Arquivos de trava internos que sejam links, ou que estejam ligados a mais de um caminho, passam a ser recusados em vez de o qg seguir o link ao proteger credenciais, sessões, permissões e instalações.
- O qg não remove mais o arquivo de trava do login OAuth ao liberar a trava, evitando que dois processos renovem a mesma credencial ao mesmo tempo e um invalide o outro.
- Se o sistema não confirmar que uma gravação chegou ao disco, o qg agora mostra erro ao salvar configurações, permissões e logins, em vez de seguir como se estivessem salvos.
- Planilhas `.xlsx` com abas demais são recusadas imediatamente com o motivo certo, mesmo quando o arquivo continua com muito conteúdo depois da lista de abas.
- Editar hooks em dois `qg` ao mesmo tempo não perde mais uma das edições: as duas alterações são mantidas.
- Renomear um provedor copia a chave para o nome novo antes de apagar a antiga: se apagar a antiga falhar, a renomeação vale mas o qg avisa que a chave ficou duplicada; se gravar falhar, a chave do nome que continua no disco é preservada.
- O campo `fila` do `qg daemon status` mostra agora quantas sessões estão esperando por vaga, em vez de repetir o número de trabalhadores ocupados. A saída JSON mantém o campo `queueDepth` e ganha o campo `busy`.
- Encerrar o daemon espera os processos das sessões terminarem de fato; se algum não terminar, o qg desiste depois do tempo limite e registra o caso.
- `/statusline` aprendeu a voltar ao padrão: pedidos como “volte ao padrão” mostram a prévia do layout original, `padrão`, `padrao` e `default` viraram atalhos além de `reset`, mudanças novas partem do layout atual e a confirmação explica como desfazer.
- Mensagens enviadas com `/agora` ou com o atalho de envio imediato entram na rodada de forma confiável, inclusive no início de um comando com espera; antes, uma corrida podia fazer a mensagem ser ignorada ou adiada.
- A leitura, criação e edição de arquivos pelo agente passaram a abrir os caminhos a partir da raiz permitida, impedindo que uma troca rápida de atalho redirecione a operação para fora do espaço permitido.
- A tabela de instalação (`docs/INSTALL.md`) não diz mais que os métodos públicos (mise, `go install`, fonte) exigem acesso: o repositório e o módulo são públicos. A referência de variáveis de ambiente (`docs/ENVIRONMENT.md`) passa a documentar `QG_PROVIDER`, `QG_API_KEY` (e `QUEBRAGALHO_API_KEY`), `QG_SKILLS_DIR`, `QG_MCP_OAUTH_TOKENS_PATH`, `QG_GITHUB_API` e `MAX_MCP_OUTPUT_TOKENS`.
- O modo stream-json aceita imagens com exatamente o tamanho máximo permitido, em vez de recusá-las por causa do arredondamento do base64.
- Cancelar uma sessão ACP não trava mais quando a conexão não responde ao cancelamento.
- A mensagem de sessão aberta em outro terminal não mostra mais um PID antigo quando o registro do dono não pôde ser gravado.
- Instalar plugin ou skill avisa quando a versão antiga não pôde ser removida, em vez de relatar sucesso e deixar restos para trás; a versão nova instalada continua valendo.
- No Linux, quando o bloqueio de sockets Unix é pedido e o filtro seccomp não pode ser aplicado, o qg agora recusa a execução com erro claro em vez de rodar o comando sem essa proteção.
- Erros de configuração, eventos `stream-json` e a auditoria de hooks passaram a usar a mesma proteção contra segredos; saídas de hooks não gravam mais chaves e tokens em texto puro, e a leitura de código não apaga mais referências comuns a variáveis de ambiente.
- No Linux, o `/tmp` separado do isolamento voltou a mostrar pastas liberadas para leitura dentro de `/tmp`, em vez de escondê-las.
- No Linux, o bloqueio de sockets Unix e a proteção de rede isolada agora sempre valem para o comando executado (antes, podiam não ser aplicados em raros casos).

### Mudanças

- A gravação da continuação das sessões mudou de formato: conversas longas gravam bem menos no disco a cada passo. Se você voltar para uma versão anterior do qg, ela reconstrói pelo histórico salvo as sessões gravadas por esta versão (imagens e raciocínio anteriores não voltam).
- Retomar sessões ficou mais rápido, inclusive depois de várias compactações e ao abrir a lista de sessões.
- A busca de conversas (`/search` e `qg search`) e a exibição da resposta enquanto ela é gerada ficaram mais rápidas; o qg também deixou de varrer o projeto duas vezes ao preparar cada pedido.
- `--api-key` continua funcionando, mas agora avisa que a chave fica no histórico do shell e na lista de processos; prefira `QG_API_KEY` ou `--api-key-stdin`.
- No Linux, cada comando no isolamento passa a usar um `/tmp` separado e novo: arquivos e sockets criados ali não aparecem no `/tmp` do computador nem no `/tmp` dos próximos comandos.
- O qg passa a ser compilado com Go 1.26.12, que corrige falhas de segurança nas conexões HTTP. Instalar pela fonte ou com `go install` agora exige Go 1.26.12 ou mais novo.

## 0.0.26 — 2026-12-08

### Novidades

- O `qg exec` aceita servidores MCP só para aquela execução, com `--mcp-config` (JSON ou caminho de arquivo, pode repetir) ou com a variável `QG_MCP_SERVERS`. Nada é gravado na sua configuração. Os cabeçalhos aceitam `${VAR}`, o login OAuth não é aceito e um nome que já existe na sua configuração é recusado. Nos modos `auto` e `member` esses servidores não conectam.

### Correções

- Com o isolamento (sandbox) desligado, o modo aprovação voltou a pedir sua aprovação: antes, comandos de shell, edições de arquivos e o controle do navegador ou do computador falhavam com erro de permissão sem perguntar. A skill `/computer-use` também orienta melhor quando o controle não está disponível ou quando a aprovação é negada.
- Ao usar uma skill com `/nome`, a conversa e o resume mostram o que você digitou; as instruções internas da skill continuam indo só para o modelo.

## 0.0.25 — 2026-12-08

### Novidades

- Juiz de permissões opcional: escolha um modelo de decisão em `sandbox.decisionModel` (`jev-1.14`, `jev-1.13` ou `gpt-6-luna-decisions`), também pelo painel `/config`, e o qg libera sozinho comandos claramente seguros, como ler arquivos, buscar texto, ver o estado do git e rodar os testes do projeto, quando o modelo tem pelo menos 85% de certeza. Cada liberação vale só para aquele comando e aparece na conversa com o modelo e a certeza. Quando o juiz não libera, o motivo aparece no pedido de aprovação. Edições de arquivo, rede, comandos destrutivos, caminhos de credenciais, pedidos para sair do isolamento e qualquer comando com variáveis ou curingas continuam pedindo sua aprovação. No `qg exec`, o juiz só age com a flag `--permission-judge`. No Windows o juiz fica desligado.
- Modo experimental `/mega-brain`: depois que o agente edita arquivos, o qg roda as checagens do projeto e mostra o resultado ao agente na rodada seguinte, para ele corrigir o que quebrou antes de dizer que terminou. `/mega-brain status` mostra se o modo está ligado e `/mega-brain off` desliga. No `qg exec`, use `--mode mega-brain`.
- Colar na caixa de mensagem só uma chave de API da Anthropic, da OpenAI ou do Google agora abre um campo mascarado em vez de deixar a chave no texto. Enter guarda a chave no cofre de credenciais e Esc descarta. Nos dois casos a chave não vai para a conversa nem para o modelo.

- `qg login --base-url <url> --name <perfil>` conecta o qg a outro endpoint compatível com OpenAI (gateway próprio, proxy, OpenRouter, LiteLLM, Ollama): a chave é conferida nesse endereço e guardada no cofre de credenciais com o nome do perfil, e `--model` define o modelo padrão dele. O endereço precisa ser https (http só para localhost e redes privadas) e não pode trazer usuário e senha. A chave desse perfil nunca vai para o gateway do Quebra Galho: os comandos da conta (saldo, chave, modelos) e o `qg logout` só mexem no perfil do Quebra Galho.
- `qg login --oauth <perfil> --base-url <url>` faz login OAuth (PKCE, callback em 127.0.0.1, `--no-browser` só mostra o link) num endpoint próprio compatível com OpenAI. O token é conferido nesse endereço e só é usado nele: se o perfil passar a apontar para outro endereço, por exemplo por um `.qg/config.json` de projeto, o qg recusa e pede novo login em vez de enviar o token. As variáveis `QG_OAUTH_<PERFIL>_*` só são necessárias no login, porque o client_id e a URL do token ficam guardados com o login e o token é renovado sem elas ao abrir o provedor. `qg auth logout <perfil>` apaga o login (o `qg logout` só mexe no perfil do Quebra Galho). Rodar o login de novo sobre um perfil que tinha chave própria passa a descartar essa chave, para o token valer. `qg providers remove <perfil>` também apaga o login OAuth do perfil, e `qg providers rename <antigo> <novo>` leva o login para o nome novo (se já existir um login com esse nome, ele é mantido e o qg avisa).

### Mudanças

- Os tokens OAuth (logins de provedor e de servidores MCP) passam a ser gravados criptografados por padrão. Um arquivo antigo em texto puro continua sendo lido e é regravado criptografado na próxima gravação; `QG_OAUTH_STORAGE=file` mantém texto puro. No macOS o padrão é o arquivo criptografado (o Keychain só com `QG_OAUTH_STORAGE=keyring`). Versões anteriores do qg só leem o arquivo criptografado com `QG_OAUTH_STORAGE=encrypted-file`.

### Correções

- Um comando de shell que traga o mesmo argumento duas vezes com nomes diferentes e valores diferentes (por exemplo `cmd` e `command`) agora sempre pede sua aprovação, em vez de ser liberado por uma permissão salva por prefixo.

- Na autocorreção (`/mega-brain`, `/selfcorrect on` e `qg exec --mode mega-brain`), estourar o tempo limite das checagens do projeto não conta mais como falha nem gasta tentativas: o qg avisa que o resultado ficou inconclusivo. Falhas de verdade continuam pedindo correção.
- Atualizar logo depois de uma versão nova sair não mostra mais erro do npm quando o pacote ainda está sendo liberado; o qg explica para tentar de novo em alguns minutos e abre a versão atual. A publicação também espera os pacotes de plataforma e o pacote principal ficarem disponíveis antes de terminar.
- Skills instaladas como atalho (symlink), como as do `~/.agents/skills`, agora aparecem no qg. Os atalhos das pastas pessoais podem apontar para fora da pasta de skills; os de plugins continuam confinados à pasta do plugin por segurança.
- Instalar uma skill de um repositório git não segue mais atalhos que apontem para fora do clone, evitando copiar arquivos pessoais por acidente. Fontes locais escolhidas pelo usuário continuam podendo usar atalhos.

## 0.0.24 — 2026-12-06

### Novidades

- Geração de imagens pelo QG: `/imagem` lista os modelos com preço por imagem em 1K, e `/imagem <modelo> <descrição>` faz o pedido. Também dá para pedir na conversa nomeando o modelo. Antes de gastar, o qg sempre mostra modelo, resolução, preço e saldo e espera sua aprovação. A imagem é salva em `qg-media/` dentro do projeto, aparece como miniatura na conversa e, se algo falhar depois da cobrança, o aviso deixa claro que a geração foi cobrada.
- Geração de vídeos pelo QG: `/video` lista os modelos com preço por segundo, e `/video <modelo> <descrição>` começa a geração com aprovação de modelo, duração, resolução, preço e saldo. O andamento fica em segundo plano, com progresso no rodapé e aviso quando o arquivo é salvo em `qg-media/`; `/video cancelar` interrompe o que ainda pode ser cancelado. Dá para usar uma imagem do projeto como primeiro quadro, inclusive uma imagem gerada antes.
- Documentos do Word e do Excel no chat: dá para arrastar, colar ou anexar com `/image` arquivos `.docx` e `.xlsx`; o qg extrai o texto no próprio programa, incluindo tabelas, planilhas, datas e o valor salvo das fórmulas, e mostra o anexo como `[Doc #N]`. Arquivos protegidos por senha, corrompidos ou grandes demais são recusados com explicação.
- `qg --model <modelo>` (ou `-m`) abre a interface interativa já naquele modelo só para a sessão, sem mudar sua configuração. Ao retomar uma conversa, o modelo pedido vence o gravado e o qg avisa a troca.
- Mensagens entre sessões do qg agora podem ser marcadas como resposta a uma mensagem anterior: a sessão que recebe vê o identificador da pergunta, e respostas iguais a perguntas diferentes não são descartadas como repetidas.
- Nova ferramenta `ask_session` para uma sessão perguntar a outra e esperar uma resposta associada à pergunta, com tempo limite, proteção contra esperas cruzadas e aviso de que a resposta é entrada de outro agente, não autoridade do usuário.

### Mudanças

- Modelos que não servem para conversa — como os de imagem e vídeo — saíram das listas de modelo de conversa (`qg models`, `/model`, configuração inicial e retomada); eles aparecem nos comandos próprios de mídia.
- Os arquivos de mídia salvos em `qg-media/` são criados sem seguir links simbólicos ou junções no caminho e sem substituir um arquivo existente.
- A leitura de arquivos pelo agente ficou mais rápida, e a rolagem da conversa ficou mais leve em sessões longas.

### Correções

- Anexos de imagem passam a ser aceitos em modelos que o provedor informa como capazes de enxergar imagens (por exemplo, minimax-m4); antes alguns eram recusados por não constarem no catálogo local.
- A proteção contra gasto com mídia sem pedido explícito entende negações: "não use o modelo tal" não libera mais esse modelo. Quando o agente pergunta qual modelo usar, a resposta que você digita passa a contar como escolha explícita.
- Cancelar vídeo ficou mais confiável: o qg confirma o estado antes de cancelar, baixa o que já ficou pronto em vez de apagar um vídeo cobrado, diz exatamente o que foi cancelado e não deixa arquivo parcial ao sair no meio de um download.
- Se a resposta da criação de um vídeo vier incompleta, o agente é orientado a perguntar antes de tentar de novo, em vez de arriscar reservar ou cobrar duas vezes.
- Os contadores de tokens não estouram mais em sessões extremamente longas, evitando totais sem sentido.
- O ditado por voz acompanha melhor a fala no texto parcial quando o reconhecimento atrasa; o texto final continua o mesmo.
- A espera com uma ferramenta rodando mostra a ação e "aguardando a ferramenta" em português, em vez do texto genérico "still generating"; os avisos de espera foram traduzidos.
- No Windows, quando o isolamento bloqueia o redirecionamento `2>&1`, o qg orienta o modelo a retirar esse redirecionamento porque a saída de erro já é capturada, em vez de repetir o comando.
- Digitar `/imagem` não tropeça mais em `/image`: o espaço para argumentos só entra quando o nome do comando terminou.
- O cartão de aprovação de vídeo mostra o caminho do quadro inicial com barras `/` também no Windows.

## 0.0.23 — 2026-12-03

### Novidades

- Colar com Ctrl+V (Cmd+V no macOS, Alt+V também vale) agora traz imagem e arquivos da área de transferência como anexo: a imagem copiada vira anexo com prévia, arquivos copiados no Finder, no Explorer ou no gerenciador do Linux anexam como arrastar (imagem e PDF), e colar um link `file://` também anexa a imagem. Se o modelo não enxerga imagens, o qg avisa em português em vez de enviar. No macOS a leitura é feita dentro do próprio qg, sem programa extra; no Linux, se faltar a ferramenta da área de transferência, aparece um aviso único dizendo o que instalar.
- Vídeo no chat: colar ou arrastar um vídeo (ou GIF animado) anexa quadros extraídos como imagens, com aviso em português quando o modelo não entende imagem. A extração roda em segundo plano (dá para continuar digitando, e o envio espera terminar), mostra um só indicador por vídeo e entende o `/btw`. O comando novo `qg ffmpeg` mostra se o programa usado é o do sistema ou o gerenciado e baixa a versão fixada com conferência de integridade; a interface nunca baixa sozinha e explica como instalar no seu sistema quando ele falta.
- Caminhos de arquivo na conversa viraram links clicáveis: Ctrl+clique abre o arquivo no programa padrão (Cmd+clique no macOS), inclusive quando o caminho quebrou de linha no meio. Anexos da caixa de mensagem também abrem no aplicativo do sistema. Por segurança, links para programas e lançadores (`.exe`, `.command`, `.desktop` e outros) são recusados em vez de abertos.
- Hooks novos para quem integra o qg em outra ferramenta: eventos de pedido de permissão e de pergunta ao usuário disparam na hora em que o agente trava esperando você, e o início da sessão agora leva o pedido junto.

### Mudanças

- No Windows, o isolamento (sandbox) concede ao processo só a pasta `%TEMP%`, sem reescrever o que já existia nela: dá para criar arquivos e pastas novos, mas não gravar, apagar ou renomear o que já estava lá. Detalhes em `docs/EXTENDING.md` (“Windows: writes to the host `%TEMP%`”).
- No Windows, comandos com isolamento e hooks não estouram mais o limite de 30 segundos em máquina com a `%TEMP%` cheia: o qg não reescreve mais a permissão de tudo o que já estava lá, então a preparação termina rápido.

### Correções

- Avisos de erro na interface quebram linha em vez de cortar o texto com reticências.
- Uma rajada de teclas com caminho anexável (colar ou digitar rápido) vira anexo em vez de texto solto.

## 0.0.22 — 2026-11-18

### Novidades

- Releases assinadas: a partir desta versão, cada arquivo publicado vem com uma assinatura Sigstore. Os instaladores conferem a assinatura quando o `cosign` está instalado no computador e, sem ele, seguem conferindo o SHA-256 como antes. O `docs/INSTALL.md` mostra como verificar à mão.
- `qg exec --resume` envia o histórico de verdade da conversa retomada quando ele cabe na janela de contexto do modelo.
- Ditado por voz sem rede: os modelos locais de reconhecimento em tempo real rodam dentro do próprio qg, sem abrir um servidor no computador.
- A statusline personalizada mostra loops ativos, o download do ditado e a atualização disponível.

### Mudanças

- O ambiente isolado bloqueia a leitura de credenciais e tokens (como `~/.ssh`, `~/.aws`, `~/.config/gh` e `~/.npmrc`), mantendo legíveis os plugins, especialistas e comandos do qg.
- Comandos do git que só leem passam a conferir a configuração do repositório antes de rodar sem pedir aprovação, e pedem aprovação quando o repositório configura hooks que executariam programas.
- O aviso de `--auto high` sem isolamento deixa claro que o modelo terá acesso total.
- No Windows, o isolamento ficou mais completo: as pastas `.qg` e `.agents` ficam protegidas mesmo quando ainda não existem, o `qg sandbox setup` vale para qualquer pasta, e o aviso de setup pendente voltou a aparecer.
- Gravar cada passo da sessão ficou cerca de 3 vezes mais rápido, sem perder a proteção contra queda de energia.
- O painel do `/autocompact` avisa quando o limite escolhido fica abaixo de 50 mil tokens.
- Depois de resumir a conversa, a barra lateral e a retomada mostram o contexto que realmente sobrou, e o `/goal` conta os tokens do resumo.
- No Windows, o comando da statusline termina junto com o qg.

### Correções

- Clicar com o mouse nos seletores não faz mais a lista rolar.
- Segurar Espaço para ditar funciona mesmo quando o teclado repete a tecla devagar.
- Voltar no histórico (`rewind`) não repete mais a numeração dos eventos da sessão.
- Um processo em segundo plano encerrado ao mesmo tempo em que termina sozinho não fica mais com dois estados finais.
- Ao abrir um novo pedido de permissão, o anterior é negado em vez de ficar pendurado.
- No Windows: o qg acha os programas instalados fora de `C:\Program Files` e explica como encontrar a janela de apps da Microsoft Store depois de abri-los.

## 0.0.21 — 2026-11-17

### Novidades

- Controle do navegador: o qg abre sites, pesquisa, clica, preenche formulários e lê páginas por você, num navegador que fica escondido. Ele usa o Chrome, Chromium, Brave ou Edge que você já tem; se não houver nenhum, baixa um navegador uma única vez (no Linux ARM64, explica como instalar o Chromium do sistema). Quando um site pede login ou CAPTCHA, a janela aparece para você mesmo entrar: o qg nunca pede sua senha pelo chat. Ligue ou desligue em `/config` → "Controle do navegador", e use `/browser-use` para pedir direto.
- Controle do computador: o qg vê e usa as janelas de outros programas (clicar, digitar, ler o que está na tela). Ligue ou desligue em `/config` → "Controle do computador", e use `/computer-use` para pedir direto. No Windows, se faltar o Visual C++ da Microsoft, o qg explica como instalar.
- O qg baixa os componentes do controle do navegador e do computador no primeiro uso e confere que cada arquivo é exatamente o esperado antes de rodar.
- `/config` novo: um painel só, com busca, todo em português, que cabe em qualquer tamanho de terminal.
- `/style` em português, com seletor, e a escolha fica salva para as próximas vezes.

### Mudanças

- `/goal` mais barato e mais rápido com o mesmo acerto: nos nossos testes, cada meta custou de 11% a 25% menos e terminou até 39% antes, porque o modelo encerra na mesma vez em que conclui e não refaz verificações já feitas.
- A linha "Continuando meta" mostra só a primeira linha do objetivo, e um objetivo com mais de 4.000 caracteres é recusado com explicação em português.
- O limite de turnos por execução subiu de 80 para 400.
- Saíram os comandos `/fast`, `/turns` e `/profile`, e a opção `--exec-profile` do `qg exec`.
- O resumo feito pelo `/compact` entra no contador de uso e custo.

### Correções

- `/compact` não falha mais com resumo vazio.
- `/goal --tokens N` mantém as quebras de linha do objetivo.

## 0.0.20 — 2026-11-16

### Novidades

- `/voice`: ditado por voz segurando Espaço. Rode `/voice` uma vez e o qg oferece baixar o reconhecimento de fala (487 MB, com barra de progresso); depois disso o modo de voz liga sozinho e continua ligado nas próximas vezes. Segure Espaço por 2 segundos, fale e solte: o texto aparece na caixa enquanto você fala e nada é enviado sem Enter. O reconhecimento roda no seu computador, entende português e mais 24 idiomas, e sua voz não é enviada a lugar nenhum.
- No macOS e no Windows o ditado grava pelo próprio qg, sem instalar outro programa. Ao ligar, o qg testa o microfone e, se ele não entrega som, mostra onde liberar a permissão.
- `/autocompact`: você escolhe a partir de quantos tokens o qg resume a conversa sozinho, por exemplo `/autocompact 400k`, ou `off` para desligar. Sem argumento, abre um painel para escolher. O valor fica salvo e vale também para o `qg exec`.
- No Windows, quando o ambiente isolado não consegue iniciar, o qg explica o motivo e o que fazer.

### Mudanças

- Atualização e instaladores só aceitam downloads por HTTPS; um endereço sem HTTPS é recusado.
- No Windows, a saída de programas que escrevem em UTF-16 aparece legível, em vez de caracteres trocados.
- Arquivos de sessão e de configuração são gravados de forma mais segura: uma queda de energia ou um arquivo travado por outro programa não deixa mais o arquivo pela metade.
- Servidores MCP que demoram a responder na abertura continuam sendo tentados em segundo plano.

### Correções

- Ctrl+C durante uma gravação de voz cancela o ditado, em vez de apagar o texto digitado.
- `/clear`, `/spec`, retomar e voltar no histórico são recusados enquanto a conversa está sendo resumida, e `/clear` é recusado dentro do `/btw`; antes podiam deixar a conversa em estado estranho.
- Cliques com o mouse acertam a linha certa no seletor de modelos e nas mensagens com anexo, e a rolagem dentro da conversa de um subagente parou de pular.
- A preferência de modelo usado para resumir a conversa (`preferences.compactionModel`) voltou a ser respeitada.
- Comandos do git com opções que executam outros programas passam a pedir aprovação.
- Uma resposta interrompida no `qg exec` e no modo JSON termina com erro claro, em vez de parecer concluída.
- No Windows: o qg acessa arquivos em outro disco quando você autoriza, e o instalador avisa quando o arquivo de verificação vem vazio.
- Uma remoção do qg interrompida no meio é desfeita na próxima execução, sem deixar a instalação quebrada.

## 0.0.19 — 2026-11-14

### Novidades

- Mensagens na fila: o que você envia enquanto o modelo trabalha entra logo depois da ação atual, sem esperar a resposta terminar. Cada mensagem aparece no histórico, esmaecida, até ser lida, e ↑ edita a última. `Ctrl+Enter` ou `/agora` manda na hora; Esc duas vezes devolve a fila para a caixa de texto.
- `/statusline`: você descreve a barra de status que quer e o modelo monta, com prévia antes de salvar. Dá para escolher os campos (modelo, contexto, cache, custo, branch e outros) ou usar um script seu, que recebe os dados da sessão e roda com tempo limite, sem deixar processo sobrando.
- Subagentes visíveis: cada subagente ganha uma linha com tempo, tokens e custo, atualizada ao vivo. Enter abre a conversa dele, e dá para pará-lo dali.
- `/mcp`: mostra o estado de cada servidor MCP, o motivo de uma falha e as ferramentas de cada um. Na configuração, cada servidor aceita `enabled_tools`, `disabled_tools`, tempo limite próprio e variáveis de ambiente. Servidores declarados no projeto pedem sua aprovação uma vez antes de rodar.
- Skills na caixa de texto: Enter numa skill do menu coloca a skill no texto, sem enviar, e dá para juntar várias na mesma mensagem.
- Skills do ambiente: o qg reconhece sozinho onde está rodando e deixa a skill desse ambiente sempre à vista do modelo. O `qg doctor` mostra o que encontrou.
- Cache à vista: a barra de status e a aba de uso mostram quanto da conversa veio do cache do provedor.

### Mudanças

- Conversas mais baratas: quando o projeto muda no meio da conversa, o qg manda só o que mudou e mantém igual o começo das mensagens, para o provedor aproveitar o cache. Numa conversa real de 7 turnos, cada chamada saiu pela metade do preço e a conversa terminou 30% menor.
- Erros do provedor: o qg tenta de novo sozinho até 10 vezes, com contagem regressiva na tela, e Esc cancela. Uma resposta cortada no meio é descartada e refeita, em vez de ficar pela metade.
- MCP mais estável: um servidor que cai reconecta sozinho, uma chamada nunca roda duas vezes, e um servidor fora do ar não trava mais a abertura do qg; ele segue tentando em segundo plano.
- Diff no topo: os números do diff e do PR atualizam logo depois de cada ferramenta, e sem PR aberto o diff é contra a branch principal do repositório.
- Saídas muito grandes de ferramentas são conferidas bem mais rápido na hora de esconder segredos, sem deixar nenhum passar.
- Go atualizado, com as falhas de segurança conhecidas corrigidas.

### Correções

- No Ubuntu 24.04 e em outros Linux que bloqueiam o ambiente isolado, o qg percebe isso ao abrir e avisa uma vez na tela que os comandos rodam sem isolamento; o `qg doctor` explica como resolver. Antes, os comandos falhavam com erro de rede ou de permissão sem dizer o motivo.

## 0.0.18 — 2026-11-11

### Novidades

- Retomada exata de sessão: `qg --continue`, `qg --resume`, `-c` e `/resume` voltam exatamente para onde a conversa parou, sem resumo, sem compactar e sem chamar o modelo. Ao sair, o qg mostra `Para continuar: qg --continue <id>`; sem id, o `--continue` pega a sessão mais recente da pasta e o `--resume` abre a lista. Vale depois de fechar o terminal, de um kill, de cancelar com Esc e de trocar de modelo: o modelo, o esforço e o provedor voltam como estavam, e o turno seguinte continua do histórico real. Se a conversa mudou desde o último salvamento, o qg avisa em português o que recuperou (por exemplo `Turno interrompido recuperado: 3 passos restaurados`).
- Proteção contra dois terminais na mesma sessão: se a sessão já está aberta em outro terminal, o segundo qg recusa em português dizendo o PID (`Esta sessão está aberta em outro terminal (PID 123). Feche lá ou use /fork.`) em vez de misturar as duas conversas. Vale para o TUI e para o `qg exec --resume`; o `--fork` continua liberado, porque só lê a sessão original. No Windows, a recusa agora também mostra o PID do terminal que segura a sessão (antes só mostrava no Linux e no macOS).
- Animação de trabalho com palavras que mudam: enquanto o modelo trabalha, a palavra troca a cada 3 segundos entre Quebrando o Galho, Lapidando, Cozinhando 🔥, Trabalhando, Pensando, Dando um jeito, No capricho, Fuçando e Caprichando (sorteada a cada resposta). Com movimento reduzido, fica `Trabalhando` fixo.

### Desempenho

- `/resume` mais rápido em sessões com muitos arquivos: a escolha da cor do código agora usa um índice por extensão em vez de varrer todos os padrões a cada arquivo. Numa sessão de 82 turnos, a primeira tela cai de 0,40 s para 0,25 s, com ~20% menos CPU. Nenhuma cor muda.
- Desenho da conversa com menos alocações: a chave do cache de linhas e de alturas não copia mais o texto inteiro de cada linha (acerto no cache passa de 10 alocações para 0) e a animação de trabalho foi memorizada (130 para 29 alocações por quadro). Na tela, nada muda.

## 0.0.17 — 2026-11-06

### Mudanças

- O aviso de versão nova aparece já na primeira vez que você abre o qg depois de uma versão sair. Ao abrir, se a última verificação tiver mais de 10 minutos, o qg pergunta se há versão nova e espera no máximo 1,5 segundo; se a internet estiver lenta ou fora, ele abre normal e verifica em segundo plano. A verificação agora acontece a cada 10 minutos, não mais a cada hora.

## 0.0.16 — 2026-11-06

### Novidades

- Velocidade de tokens: enquanto o modelo escreve, a borda de cima da caixa de texto mostra a velocidade ao lado do nome do modelo, por exemplo `● 60 tok/s · modelo`; ao terminar, o número fica apagado. O recibo de cada resposta mostra a velocidade no lugar da contagem de tokens.
- Tela inicial nova: um cartão com o mascote, `quebragalho.dev`, o slogan "democratizando a ia. ♥" e os detalhes da sessão (pasta, branch, modelo e versão). O `qg --version` mostra o nome em letras grandes, ou em texto em terminal estreito. O tema escuro ganhou um lima novo e cinzas novos.

### Mudanças

- O pacote do npm agora se chama `@quebragalho/cli`. Quem instalou pelo nome antigo, `@quebragalho-dev/cli`, passa para o nome novo sozinho ao atualizar (`qg upgrade` ou o aviso ao abrir); a chave salva e as configurações continuam. Para instalar do zero: `npm install -g @quebragalho/cli`.

### Correções

- Sessões longas não travam mais: rolar, passar o mouse e digitar voltam a responder na hora. Antes, em sessões com centenas de mensagens, uma letra digitada podia demorar quase 2 minutos para aparecer.

## 0.0.15 — 2026-11-03

### Novidades

- Medidor de contexto ao vivo: a borda de baixo da caixa de texto enche conforme o modelo usa o contexto, verde até 59%, âmbar até 84% e vermelho a partir de 85%. A linha de status mostra o uso, por exemplo `30% · 300k/1m`. O tamanho do contexto vem do catálogo de cada modelo. O nome do modelo foi para a borda de cima.
- `/model` novo: abre já buscando, separa Favoritos, Recentes e Catálogo, e mostra o tamanho do contexto e o preço de cada modelo. O modelo marcado mostra o que sabe fazer e o preço de saída. Como as letras vão para a busca, "só nesta sessão" passou para Alt+s e favoritar para Alt+f. Tab abre o nível.
- `/effort` novo: os níveis aparecem em escada, com pontos e uma frase curta em cada um, e só aparecem os níveis que o modelo aceita.

### Mudanças

- `/clear` agora começa uma conversa nova, como o `/new`; a anterior continua no `/resume`. Antes ele só limpava a tela, e o modelo seguia com a conversa inteira.
- Trocar de modelo mantém a conversa, e o medidor passa a mostrar o uso contra o tamanho do modelo novo.

## 0.0.14 — 2026-11-03

### Correções

- No Linux, o qg encontra o ambiente isolado mesmo quando instalado pelo npm ou numa pasta fora do PATH. Antes, nesses casos, os comandos do agente rodavam sem isolamento (só com o pedido de permissão), e o `qg doctor` dizia que o ambiente isolado não estava disponível.
- O `qg doctor` diz qual peça do ambiente isolado falta no Linux e como resolver.
- A resposta do modelo não trava mais no Linux e no Windows quando o provedor não fecha a conexão no fim.
- No Windows, atualizar o qg instalado pelo npm não deixa mais uma pasta de ~200 MB sobrando. Quem está na 0.0.13 ou antes ainda passa pelo jeito antigo uma última vez.
- `qg cron list --json`, `qg trust list --json` e `qg trust remove --json` agora devolvem JSON de verdade; o prompt das tarefas agendadas aparece com segredos escondidos.

### Interface em português

- Motivos dos pedidos de permissão, linhas de negado, cartões do /model, /profile e /effort, e saída de hooks, plugins, context e especialistas agora em português. A explicação de um passo do plano também vem em português.

## 0.0.13 — 2026-11-03

### Correções

- Quem instalou o qg pelo npm numa pasta própria agora recebe a atualização nessa pasta; antes o qg dizia que tinha atualizado, mas continuava na versão antiga.
- O qg só diz que atualizou depois de conferir a versão nova; se não der para atualizar, mostra o comando para fazer à mão.
- Mensagens da atualização em português.

Quem instalou pelo npm numa pasta própria e está na 0.0.11 ou na 0.0.12: para chegar à 0.0.13, rode `npm install -g --prefix "<pasta>" @quebragalho-dev/cli@latest`. A atualização automática dessas versões ainda usa o jeito antigo.

## 0.0.12 — 2026-11-03

### Correções

- Atualizar o qg pelo script de instalação com o qg aberto não quebra mais a instalação (macOS, Linux, Windows); se algo falhar, a versão anterior continua instalada.

## 0.0.11 — 2026-11-02

### Novidades

- O qg avisa no rodapé quando sai uma versão nova e oferece atualizar ao abrir.
- No modo sem confirmação, o qg libera leitura, escrita, busca e rede sem pedir aprovações no meio do caminho.
- No macOS, quando um programa tenta acessar a rede, o qg pede permissão em vez de falhar com erro estranho de DNS.
- Binário nativo para Windows ARM64: quem usa Windows em ARM não precisa mais da emulação do build x64.
- O pet saiu do QG. Quem usava pode apagar à mão a pasta `pets/` dentro da pasta de config do qg.
- Interface em português: ajuda, configuração, permissões, gestão e instalação falam pt-BR. Comandos e opções continuam em inglês.
- Apertar Enter também avança a tela de boas-vindas da configuração inicial (antes só a barra de espaço avançava).

### Correções

- O qg não congela mais ao abrir quando o serviço de mensagens entre sessões falha (por exemplo, com caminho de pasta muito longo).
- O modelo agora recebe o histórico real da conversa entre turnos.
- As retomadas de sessão (/resume) mantêm a última resposta e quem falou.
- Tratamento de chaves e inicialização de language servers mais seguro.
- Tabela de preços do gateway atualizada: o custo mostrado está certo, e modelo sem preço aparece como sem preço.
- Quando o modelo não está liberado para a conta, o qg diz que o modelo está indisponível e sugere escolher outro, em vez de erro de chave.

### Desempenho

- No gateway do QG, a continuação da conversa reaproveita o início do pedido, e o custo de entrada cai em média ~60%.
- A busca (grep) pula arquivos binários, gastando menos tokens.
- A geração do título da sessão usa raciocínio mínimo, com no máximo 2 tentativas.
- Enquanto a resposta chega, o qg usa menos CPU: a média cai de 10,9% para 8,2%, e o pico cai de 17,4% para 11,2%.

### Distribuição

- Instalação sem erro EBADENGINE no Node 18 ao 24: o agent-browser ficou na versão 0.27.0, que não exige Node 24.
- Guia de instalação explica o bloqueio do PowerShell ao `qg.ps1` e as saídas (`qg.cmd` ou liberar scripts locais).

## 0.0.10 — 2026-10-28

### Novidades

- Kits para programadores (SDKs) em TypeScript e Python: dá para usar o qg dentro de outros programas.
- Os kits estão publicados no npm e no PyPI.
- O uso de cada chamada agora informa o custo, e permissões negadas aparecem no resultado para quem usa os kits.

## 0.0.9 — 2026-10-28

### Mudanças

- Ajuste interno no processo de publicação (sem mudança para quem usa).

## 0.0.8 — 2026-10-28

### Mudanças

- Ajuste interno no processo de publicação (sem mudança para quem usa).

## 0.0.7 — 2026-10-28

### Correções

- Corrige a instalação no Windows pelo arquivo .zip, que vinha com arquivos auxiliares quebrados.

## 0.0.6 — 2026-10-28

### Novidades

- Entrar com a conta Quebra Galho pelo navegador no primeiro uso (com opção sem navegador).
- Comando /logout no TUI e `qg logout` no terminal.

### Correções

- Ajustes no login pelo navegador: link sempre completo e colar direto no campo.
- Atualização de segurança na base do qg.

### Mudanças

- O instalador e o `qg update` voltam a baixar direto do repositório oficial em vez do espelho.

## 0.0.5 — 2026-10-12

### Correções

- O instalador do Windows e o `qg update` passam a baixar do espelho público por padrão.

## 0.0.4 — 2026-10-10

### Novidades

- O instalador mostra o progresso do download e sugere o que fazer se falhar; se a pasta não permitir escrita, ele tenta outra sozinho.

### Mudanças

- A barra de contexto ficou mais limpa e a troca de provedores saiu da interface.

## 0.0.3 — 2026-10-10

### Novidades

- Painel /plan e melhorias nas telas de esforço, preços e uso.

### Correções

- Links de instalação corrigidos para o espelho público, com o README explicando a instalação por ele.

## 0.0.2 — 2026-10-10

### Novidades

- Visual novo no terminal: símbolo Q, paleta Quebra Galho e bichinhos (pets).
- Painéis /effort, /model e /usage, barra de estado com custo e contexto, e melhorias no campo de mensagem.
- Instalação passa a usar o espelho público, no install.sh e no pacote npm.

### Correções

- Acerto na largura da interface, que quebrava em alguns terminais.

## 0.0.1 — 2026-10-09

### Novidades

- Nasce o qg: assistente de programação no terminal, com login por chave e tela de boas-vindas.
- Conta Quebra Galho com entrada pelo navegador.
- Instalador que coloca o qg no PATH e pacote npm @quebragalho-dev/cli.
