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
   { "site": "", "localPort": 8090 }
   ```

   - `site` vazio: o site roda nesta máquina em `http://localhost:8090`. Serve para testar, mas só acessível neste PC.
   - `site` preenchido (ex. `"https://tela.seudominio.com"`): abre o site hospedado.

2. Entre numa sala, clique em **Compartilhar tela** e escolha uma **tela inteira**. O controle remoto só funciona com tela inteira.
3. Mande o link (**Copiar link**). Quem entrar clica em **Assistir**.

O controle remoto sempre pede a sua permissão. Uma faixa vermelha mostra quem está controlando. Para parar, aperte **Esc** no seu teclado ou clique em **Parar controle**.

Menu da bandeja: **Abrir ScreenShare**, status do helper e **Sair**. O log fica em `screenshare.log`, ao lado do exe.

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

O compose usa `network_mode: host` por causa da faixa UDP. No roteador, encaminhe `TURN_PORT` (TCP e UDP) e a faixa `TURN_RELAY_PORTS` (UDP) para o servidor.

Coloque o site atrás de um proxy HTTPS que repasse WebSocket em `/ws`, apontando para `<IP do servidor>:<porta do ADDR>`. Navegadores só compartilham tela em `https://` ou localhost.

## Desenvolver

```sh
go test ./...
go build -ldflags "-H windowsgui" -o screenshare.exe .   # Windows, sem console
go run . -server -addr :8080                              # só o site
```

As marcações e o controle remoto são só para Windows. Em outros sistemas o binário roda, mas sem eles.
