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
- **`screenshare -server`**: o site em si. Serve a página, as salas e a sinalização WebRTC, e gera credenciais temporárias do coturn. O vídeo nunca passa por ele.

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

Veja o [compose.yaml](compose.yaml):

- `TURN_URLS`: URLs do coturn, separadas por vírgula.
- `TURN_SECRET`: o `--static-auth-secret` do coturn.

Sem TURN, a conexão só usa STUN e pode falhar atrás de NAT restrito.

Coloque o site atrás de um proxy HTTPS que repasse WebSocket em `/ws`. Navegadores só compartilham tela em `https://` ou localhost.

## Desenvolver

```sh
go test ./...
go build -ldflags "-H windowsgui" -o screenshare.exe .   # Windows, sem console
go run . -server -addr :8080                              # só o site
```

As marcações e o controle remoto são só para Windows. Em outros sistemas o binário roda, mas sem eles.
