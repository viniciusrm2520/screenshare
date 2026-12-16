# ScreenShare

Compartilhe a tela com amigos pelo navegador. Quem assiste pode:

- **apontar** na sua tela: a marcação aparece no seu monitor de verdade;
- **controlar** seu mouse e teclado, se você permitir.

Tudo vem em um executável Go.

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

## Usar

1. Rode `screenshare.exe`. Na primeira execução ele cria um `screenshare.json` ao lado do exe:

   ```json
   { "site": "https://screenshare.viniciusrodrigues.dev.br", "localPort": 8090 }
   ```

   - `site` com uma URL (ex. `"https://tela.seudominio.com"`): abre esse site. Vazio usa o padrão, `https://screenshare.viniciusrodrigues.dev.br`.
   - `site` igual a `"local"`: o site roda nesta máquina em `http://localhost:8090`. Serve para testar, mas só acessível neste PC.

   Para trocar sem editar o arquivo, use **Alterar URL do site…** na bandeja. A janela mostra a URL atual, vazio volta para o site padrão e `local` usa o site deste PC. A mudança é salva no `screenshare.json` e vale na hora, sem reiniciar.

2. Entre numa sala, clique em **Compartilhar tela** e escolha uma **tela inteira**. O controle remoto só funciona com tela inteira.
3. Mande o link (**Copiar link**). Quem entrar clica em **Assistir**.

Quem assiste pode **apontar** (um círculo que some em 3 segundos) ou usar a **lousa** (o lápis): os desenhos ficam até serem apagados. Cada pessoa apaga os seus na lixeira, e quem transmite apaga todos em **Limpar lousa**. A lousa só fica disponível com o exe aberto no computador de quem transmite. Com a tela inteira compartilhada, os dois aparecem também na sua tela real.

O **chat** da sala fica embaixo, à esquerda. Quem entra depois vê as últimas mensagens e, rolando para cima, as anteriores (até 1000 por sala), que ficam só na memória do servidor. Elas somem 24 horas depois de a última pessoa sair, ou quando o servidor reinicia; até lá, quem entrar na sala com o mesmo nome vê o histórico. Para mandar uma **imagem**, cole com `Ctrl+V` e aperte Enter; clicar nela abre em tamanho grande. As imagens também ficam só na memória (até 20 MB por sala, depois saem as mais antigas). Quem transmite pode mostrar as mensagens também na própria tela, e assim no vídeo, com a opção **Mostrar o chat na minha tela e na transmissão** (na janela de compartilhar ou embaixo do preview). Sem o exe, ou compartilhando só uma janela, elas aparecem só por cima do vídeo de quem assiste.

O controle remoto sempre pede a sua permissão. Uma faixa vermelha mostra quem está controlando. Para parar, aperte **Esc** no seu teclado ou clique em **Parar controle**.

Menu da bandeja: **Abrir ScreenShare**, **Alterar URL do site…**, status do helper, **Modo Servidor**, status do servidor e **Sair**. O log fica em `screenshare.log`, ao lado do exe.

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

Opções: `-no-browser` (não abre o navegador) e `-control-dry-run` (só registra a entrada do controle, sem executar).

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
