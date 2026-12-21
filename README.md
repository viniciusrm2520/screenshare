<div align="center">

<img src="web/icon.svg" alt="" width="72" height="72">

# ScreenShare

Compartilhe a tela com amigos direto no navegador, sem cadastro.<br>
Quem assiste aponta, desenha e, se você deixar, controla o seu PC.

**[Abrir o site](https://screenshare.viniciusrodrigues.dev.br)** · **[Baixar para Windows](https://github.com/viniciusrm2520/screenshare/releases/latest/download/screenshare.exe)** · [Versões](https://github.com/viniciusrm2520/screenshare/releases/latest)

</div>

![Ana assiste à tela do Caio: desenhou uma seta e um círculo no gráfico, Bia aponta para uma barra, e o chat fica ao lado](docs/assistir.webp)

## O que dá para fazer

- **Transmitir** a tela com som, de 720p a qualidade personalizada (resolução, fps e bitrate).
- **Apontar** e **desenhar** sobre a transmissão. As marcações aparecem no monitor de verdade de quem transmite.
- **Controlar** o mouse e o teclado de quem transmite, sempre com permissão.
- **Conversar** no chat da sala, com links e imagens coladas com `Ctrl+V`.
- **Compartilhar uma pasta** do computador: quem assiste vê os arquivos em tempo real e baixa.
- **Pausar** a transmissão com um botão ou com a tecla **Pause**: quem assiste vê PAUSADO, e nada da sua tela sai.
- **Ligar e desligar** som, marcações, lousa, controle e chat durante a live.

Para assistir, basta o navegador. Para transmitir também, mas alguns recursos precisam do `screenshare.exe` aberto no computador de quem transmite:

| Quem transmite | Só o navegador | Com o `screenshare.exe` (Windows) |
|---|:---:|:---:|
| Tela e som | ✓ | ✓ |
| Chat e imagens | ✓ | ✓ |
| Compartilhar uma pasta (Chrome ou Edge) | ✓ | ✓ |
| Tecla Pause | com a página em foco | em qualquer janela |
| Marcações no seu monitor | | ✓ |
| Lousa | | ✓ |
| Controle remoto | | ✓ |
| Chat por cima do seu monitor | | ✓ |

## Começar

1. Abra **[screenshare.viniciusrodrigues.dev.br](https://screenshare.viniciusrodrigues.dev.br)**, escolha um nome de sala e o seu nome.
2. Para ter todos os recursos, baixe e abra o **[screenshare.exe](https://github.com/viniciusrm2520/screenshare/releases/latest/download/screenshare.exe)**. Ele fica na bandeja, e o site o encontra sozinho.
3. Clique em **Compartilhar tela**, escolha as opções e selecione uma **tela inteira**.
4. Mande o link com **Copiar link**. Quem entrar clica em **Assistir**.

<table>
  <tr>
    <td align="center"><img src="docs/entrar.webp" alt="Tela de entrada, com o nome da sala e o seu nome" width="400"></td>
    <td align="center"><img src="docs/compartilhar.webp" alt="Janela de compartilhar, com a qualidade e as opções de som, marcações, lousa, controle remoto e chat" width="330"></td>
  </tr>
</table>

As salas não têm senha: quem souber o nome entra. Para conversas reservadas, use um nome difícil de adivinhar.

## Recursos

### Marcações e lousa

**Apontar** mostra um círculo com o seu nome, que some em 3 segundos. Na **lousa** (o lápis), os desenhos ficam até serem apagados: cada pessoa apaga os seus na lixeira, e quem transmite apaga todos em **Limpar lousa**. Com a tela inteira compartilhada, os dois aparecem também no monitor de quem transmite.

### Controle remoto

![Aviso para quem transmite: Ana pede para controlar seu mouse e teclado, com os botões Permitir e Recusar](docs/controle.webp)

O controle sempre pede a sua permissão e só funciona com a tela inteira compartilhada. Uma faixa vermelha mostra quem está controlando. Para parar, aperte **Esc** no seu teclado ou clique em **Parar controle**.

### Chat

- **Histórico:** quem entra depois vê as últimas mensagens e, rolando para cima, as anteriores (até 1000 por sala).
- **Imagens:** cole com `Ctrl+V` e aperte Enter. Clicar nela abre em tamanho grande.
- **Duração:** tudo fica só na memória do servidor. Some 24 horas depois de a última pessoa sair, ou quando o servidor reinicia. As imagens têm um limite de 20 MB por sala; depois dele, saem as mais antigas.
- **Na tela:** com **Mostrar o chat na minha tela e na transmissão**, as mensagens aparecem sobre o monitor de quem transmite, e assim no vídeo. Sem o exe, ou compartilhando só uma janela, elas aparecem só por cima do vídeo de quem assiste.

### Pausa

**Pausar**, ao lado de **Parar transmissão**, troca a sua tela por uma imagem preta e corta o som, sem encerrar a live. Quem assiste vê PAUSADO, e o controle remoto termina. **Retomar** volta na hora, sem escolher a tela de novo.

A tecla **Pause** do teclado faz o mesmo. Com o `screenshare.exe` aberto, ela funciona em qualquer janela, até num jogo, e um aviso PAUSADO aparece no topo do seu monitor, só para você. Sem o exe, a tecla só funciona com a página do ScreenShare em foco.

### Pasta compartilhada

Durante a transmissão, clique na pasta sobre a sua prévia e em **Escolher pasta**. Quem assiste ganha o botão **Arquivos** no vídeo, navega pelas subpastas, abre imagens e baixa o que quiser. Arquivos novos, alterados ou apagados aparecem na lista em poucos segundos.

- **Só leitura:** ninguém altera nem apaga nada, nem sai da pasta escolhida. Mas tudo o que está nela, inclusive as subpastas, fica disponível para qualquer pessoa que entrar na sala. Só ficam de fora nomes que começam com ponto (`.env`, `.git`) e arquivos internos do Windows e do Office.
- **Direto entre os navegadores:** os arquivos não ficam no servidor. Sem conexão direta, passam pelo TURN e usam a banda dele. O envio diminui o ritmo quando atrapalha o vídeo.
- **Navegadores:** quem compartilha precisa do Chrome ou Edge no computador, que não aceitam pastas como Documentos e Downloads inteiras, só subpastas delas. Para baixar, serve qualquer um, com limite de 500 MB por arquivo no Firefox e no Safari.
- **Duração:** o acesso acaba ao clicar em **Parar de compartilhar** ou ao parar a transmissão.

## O programa da bandeja

O menu tem **Abrir ScreenShare**, **Alterar URL do site…**, **Modo Servidor**, o status do helper e do servidor, e **Sair**. O log fica em `screenshare.log`, ao lado do exe.

Na primeira execução ele cria um `screenshare.json`, também ao lado do exe:

```json
{ "site": "https://screenshare.viniciusrodrigues.dev.br", "localPort": 8090 }
```

- `site` com uma URL (ex. `"https://tela.seudominio.com"`): abre esse site. Vazio usa o padrão, `https://screenshare.viniciusrodrigues.dev.br`.
- `site` igual a `"local"`: o site roda nesta máquina em `http://localhost:8090`. Serve para testar, mas só é acessível neste PC.

Para trocar sem editar o arquivo, use **Alterar URL do site…**. A mudança é salva e vale na hora, sem reiniciar.

Opções de linha de comando: `-no-browser` (não abre o navegador) e `-control-dry-run` (só registra a entrada do controle, sem executar).

### Modo Servidor

Com **Modo Servidor** marcado, o próprio exe hospeda o site e o relay TURN, como o `-server` faz no Docker. Ele escuta em todas as interfaces, então um proxy HTTPS ou outras máquinas conseguem chegar nele. O estado do botão fica salvo em `screenshare.json` (`"serverMode"`) e volta igual na próxima vez que o exe abrir.

As configurações ficam em `"server"`, com os mesmos significados das variáveis da tabela abaixo:

```json
{
  "site": "https://tela.seudominio.com",
  "localPort": 8090,
  "serverMode": true,
  "server": {
    "addr": ":8080",
    "turnPublicIP": "203.0.113.10",
    "turnSecret": "...",
    "turnPort": "",
    "turnRelayPorts": "",
    "turnRelayBind": "",
    "turnAllowPeers": "",
    "turnRealm": "",
    "turnURLs": ""
  }
}
```

Um campo vazio usa a variável de ambiente correspondente e, se ela também estiver vazia, o padrão. Sem `turnPublicIP`, o servidor sobe sem TURN. Depois de editar o arquivo, desmarque e marque **Modo Servidor** de novo para aplicar as mudanças. Na primeira vez o Windows pergunta se libera o exe no firewall.

## Como funciona

```
 navegador (site)  ── WebRTC (vídeo, controle) ──  navegador (site)
        │                                                 │
   ws://127.0.0.1:37380                            /ws (sinalização)
        │                                                 │
 screenshare.exe (bandeja)                     screenshare -server (Docker)
 marcações + controle remoto                   página + salas + TURN
```

- **`screenshare.exe`**: ao abrir, fica na bandeja e abre o site no navegador padrão. Ele roda o *helper* local, que desenha as marcações sobre a tela e executa o controle remoto. O helper só aceita páginas do site configurado e de localhost.
- **`screenshare -server`**: o site em si. Serve a página, as salas e a sinalização WebRTC, e tem um relay TURN embutido. O vídeo só passa pelo relay quando a conexão direta entre os navegadores falha.

## Hospedar o site (Docker)

```sh
docker compose up -d --build
```

Veja o [compose.yaml](compose.yaml). O servidor já traz um **relay TURN embutido**, então não precisa de coturn. Quando a conexão direta entre os navegadores falha, o vídeo passa por ele.

| Variável | Padrão | Para quê |
|---|---|---|
| `ADDR` | `:8080` | Porta do site. |
| `TURN_PUBLIC_IP` | vazio | IP público do roteador. Preenchido, liga o TURN embutido. |
| `TURN_SECRET` | aleatório | Segredo das credenciais, no mesmo esquema do `use-auth-secret` do coturn. Outros apps, como o WebSpeak3, podem usar este relay com o mesmo segredo. |
| `TURN_PORT` | `3478` | Porta TURN (UDP e TCP). |
| `TURN_RELAY_PORTS` | `49152-65535` | Faixa UDP do relay. |
| `TURN_RELAY_BIND` | todas | IP local onde o relay escuta, por exemplo o IP da LAN do servidor. |
| `TURN_ALLOW_PEERS` | vazio | Faixas privadas que o relay pode alcançar, por exemplo `10.0.0.0/24`, para quem está na mesma rede do servidor. As demais faixas privadas, loopback e multicast são bloqueadas. |
| `TURN_REALM` | `screenshare` | Realm do TURN. |
| `TURN_URLS` | automático | Use para apontar para outro TURN, como um coturn. Vazio com o TURN embutido: `turn:<TURN_PUBLIC_IP>:<TURN_PORT>` em UDP e TCP. |

O compose coloca o container na rede externa `proxy` (crie uma vez com `docker network create proxy`). Aponte o proxy HTTPS para `http://screenshare:8080` e ative WebSocket, porque a sinalização passa por `/ws`. Navegadores só compartilham tela em `https://` ou localhost.

As portas do TURN são publicadas no host: no roteador, encaminhe `TURN_PORT` (TCP e UDP) e a faixa `TURN_RELAY_PORTS` (UDP) para o IP da LAN do servidor. A faixa do compose é pequena (`49160-49200`), porque o Docker mapeia uma porta por vez; ela precisa ser igual em `TURN_RELAY_PORTS` e em `ports`. Nesse modo não use `TURN_RELAY_BIND`. Para a faixa inteira, troque `networks`/`ports` por `network_mode: host` e aponte o proxy para `<IP do servidor>:<porta do ADDR>`.

## Desenvolver

```sh
go test ./...
go build -ldflags "-H windowsgui" -o screenshare.exe .   # Windows, sem console
go run . -server -addr :8080                              # só o site
```

As marcações e o controle remoto são só para Windows. Em outros sistemas o binário roda, mas sem eles.
