// ScreenShare page: rooms, screen sharing (WebRTC, one peer connection per
// viewer), pointers, and remote control through the local helper.
//
// Signaling goes through the server's /ws as {t:"signal",to,data}; `data.k`:
//   viewer -> streamer  watch | unwatch | answer | ice | ctlRequest | ctlStop
//   streamer -> viewer  offer | marks | ice | notLive | ctlGranted | ctlDeny | ctlStop
// Remote-control input travels on the "ctl" data channel the streamer opens on
// each viewer's connection, and is only acted on for the viewer in control.

const $ = (id) => document.getElementById(id);
const HELPER_URL = "ws://127.0.0.1:37380";

const QUALITY = {
  720: { height: 720, fps: 30, kbps: 2500, hint: "motion" },
  1080: { height: 1080, fps: 30, kbps: 4500, hint: "motion" },
  "1080-60": { height: 1080, fps: 60, kbps: 7000, hint: "motion" },
  source: { height: 0, fps: 60, kbps: 9000, hint: "motion" },
  text: { height: 0, fps: 5, kbps: 3000, hint: "detail" },
};

// Bitrate for a capture: 4.5 Mbps at 1080p30, scaled by pixels and (less
// than linearly) by frame rate, within what WebRTC encoders handle well.
function autoKbps(width, height, fps) {
  const px = (width * height) / (1920 * 1080);
  const kbps = 4500 * px * Math.pow(fps / 30, 0.7);
  return Math.round(Math.min(40000, Math.max(300, kbps)) / 100) * 100;
}

// The share dialog: presets, or "Avançado" with each setting on its own.
// The last choice is kept for next time.
const SHARE_FIELDS = ["share-quality", "adv-res", "adv-fps", "adv-kbps", "adv-hint"];

function loadShareChoice() {
  let saved = {};
  try {
    saved = JSON.parse(localStorage.getItem("ss:share") ?? "{}");
  } catch {}
  for (const id of SHARE_FIELDS) {
    const el = $(id);
    if (saved[id] != null && [...el.options].some((o) => o.value === saved[id])) el.value = saved[id];
  }
  $("share-advanced").hidden = $("share-quality").value !== "advanced";
}

function saveShareChoice() {
  const out = {};
  for (const id of SHARE_FIELDS) out[id] = $(id).value;
  localStorage.setItem("ss:share", JSON.stringify(out));
}

$("share-quality").onchange = () => {
  $("share-advanced").hidden = $("share-quality").value !== "advanced";
};

function chosenQuality() {
  const v = $("share-quality").value;
  if (v !== "advanced") return QUALITY[v] ?? QUALITY[1080];
  return {
    height: Number($("adv-res").value),
    fps: Number($("adv-fps").value),
    kbps: Number($("adv-kbps").value), // 0: automatic, set once the size is known
    hint: $("adv-hint").value,
  };
}

const state = {
  ws: null,
  me: null,
  room: "",
  name: "",
  peers: new Map(),
  ice: [],
  // Sharing
  media: null,
  viewers: new Map(), // viewer id -> { pc, dc, pending, answered }
  opts: { pointers: true, control: true },
  controller: null,
  prompt: null, // { id, el }
  controlNotice: null,
  // Watching
  watching: null, // { id, pc, dc, pending, remoteSet }
  pointMode: false,
  ctl: "off", // off | requesting | active
  // Helper
  helper: null,
  helperInfo: null,
  helperReply: null,
};

// ---------- helpers ----------

function colorOf(name) {
  let h = 0;
  for (const ch of name) h = (h * 31 + ch.codePointAt(0)) >>> 0;
  return `hsl(${h % 360} 65% 62%)`;
}

function hexOf(name) {
  const el = document.createElement("span");
  el.style.color = colorOf(name);
  document.body.append(el);
  const rgb = getComputedStyle(el).color.match(/\d+/g) ?? ["45", "212", "191"];
  el.remove();
  return "#" + rgb.slice(0, 3).map((v) => Number(v).toString(16).padStart(2, "0")).join("");
}

const nameOf = (id) => (id === state.me ? state.name : state.peers.get(id)?.name ?? `#${id}`);

function send(msg) {
  if (state.ws?.readyState === WebSocket.OPEN) state.ws.send(JSON.stringify(msg));
}
const signal = (to, data) => send({ t: "signal", to, data });

function notice(text, { red = false, actions = [], timeout = 0 } = {}) {
  const el = document.createElement("div");
  el.className = "notice" + (red ? " red" : "");
  const span = document.createElement("span");
  span.textContent = text;
  const box = document.createElement("span");
  box.className = "actions";
  for (const a of actions) {
    const b = document.createElement("button");
    b.textContent = a.label;
    if (a.strong) b.className = "strong";
    b.onclick = () => a.onClick(el);
    box.append(b);
  }
  if (!actions.length) {
    const b = document.createElement("button");
    b.textContent = "✕";
    b.title = "Fechar";
    b.onclick = () => el.remove();
    box.append(b);
  }
  el.append(span, box);
  $("notices").append(el);
  if (timeout) setTimeout(() => el.remove(), timeout);
  return el;
}

/** Where the picture sits inside a <video> (object-fit: contain). */
function contentRect(video) {
  const w = video.clientWidth, h = video.clientHeight;
  if (!video.videoWidth || !video.videoHeight || !w || !h) return null;
  const s = Math.min(w / video.videoWidth, h / video.videoHeight);
  const width = video.videoWidth * s, height = video.videoHeight * s;
  return { left: (w - width) / 2, top: (h - height) / 2, width, height };
}

function fraction(video, clientX, clientY, clamp = false) {
  const box = contentRect(video);
  if (!box) return null;
  const b = video.getBoundingClientRect();
  let x = (clientX - b.left - box.left) / box.width;
  let y = (clientY - b.top - box.top) / box.height;
  if (clamp) {
    x = Math.min(1, Math.max(0, x));
    y = Math.min(1, Math.max(0, y));
  }
  if (x < 0 || x > 1 || y < 0 || y > 1) return null;
  return { x: Math.round(x * 10000) / 10000, y: Math.round(y * 10000) / 10000 };
}

/** 32x18 grayscale picture of what we share, to find the right monitor. */
function thumbOf(video) {
  if (!video.videoWidth) return undefined;
  const c = document.createElement("canvas");
  c.width = 32;
  c.height = 18;
  const g = c.getContext("2d", { willReadFrequently: true });
  g.drawImage(video, 0, 0, 32, 18);
  const px = g.getImageData(0, 0, 32, 18).data;
  let s = "";
  for (let i = 0; i < px.length; i += 4) s += String.fromCharCode(Math.round((px[i] * 299 + px[i + 1] * 587 + px[i + 2] * 114) / 1000));
  return btoa(s);
}

// ---------- lobby / join ----------

function roomFromPath() {
  const m = location.pathname.match(/^\/r\/([^/]+)/);
  return m ? decodeURIComponent(m[1]) : "";
}

function showLobby() {
  $("room").hidden = true;
  $("lobby").hidden = false;
  $("join-room").value = roomFromPath();
  $("join-name").value = localStorage.getItem("ss:name") ?? "";
  ($("join-room").value ? $("join-name") : $("join-room")).focus();
}

$("join-form").addEventListener("submit", (e) => {
  e.preventDefault();
  const room = $("join-room").value.trim().toLowerCase().replace(/\s+/g, "-");
  const name = $("join-name").value.trim();
  if (!room || !name) return;
  localStorage.setItem("ss:name", name);
  if (roomFromPath() !== room) history.pushState(null, "", `/r/${encodeURIComponent(room)}`);
  join(room, name);
});

function join(room, name) {
  state.room = room;
  state.name = name;
  const ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws`);
  state.ws = ws;
  ws.onopen = () => ws.send(JSON.stringify({ t: "join", room, name }));
  ws.onmessage = (e) => onServer(JSON.parse(e.data));
  ws.onclose = (e) => {
    if (state.ws !== ws) return;
    notice(`Conexão com o servidor perdida${e.reason ? `: ${e.reason}` : ""}.`, {
      red: true,
      actions: [{ label: "Recarregar", strong: true, onClick: () => location.reload() }],
    });
  };
}

$("leave-btn").onclick = () => {
  stopShare();
  stopWatching();
  const ws = state.ws;
  state.ws = null;
  ws?.close();
  history.pushState(null, "", "/");
  location.reload();
};

$("copy-link").onclick = async () => {
  try {
    await navigator.clipboard.writeText(location.href);
    notice("Link da sala copiado.", { timeout: 2500 });
  } catch {
    notice(location.href, { timeout: 8000 });
  }
};

// ---------- server messages ----------

function onServer(m) {
  switch (m.t) {
    case "welcome":
      state.me = m.id;
      state.ice = m.ice ?? [];
      state.peers = new Map(m.peers.map((p) => [p.id, p]));
      $("lobby").hidden = true;
      $("room").hidden = false;
      $("room-title").textContent = state.room;
      document.title = `${state.room} – ScreenShare`;
      renderPeople();
      break;
    case "joined":
      state.peers.set(m.peer.id, m.peer);
      renderPeople();
      break;
    case "left":
      state.peers.delete(m.id);
      if (state.watching?.id === m.id) stopWatching("A transmissão terminou.");
      dropViewer(m.id);
      renderPeople();
      break;
    case "live": {
      const p = state.peers.get(m.id);
      if (p) p.live = m.on;
      if (!m.on && state.watching?.id === m.id) stopWatching("A transmissão terminou.");
      renderPeople();
      break;
    }
    case "signal":
      onSignal(m.from, m.data);
      break;
    case "ping":
      showPing(m.stream, m.x, m.y, m.from);
      break;
  }
}

function renderPeople() {
  const ul = $("people");
  ul.replaceChildren();
  const all = [{ id: state.me, name: state.name, live: !!state.media }, ...state.peers.values()];
  for (const p of all) {
    const li = document.createElement("li");
    if (state.watching?.id === p.id) li.className = "watching";
    const av = document.createElement("span");
    av.className = "avatar";
    av.style.background = colorOf(p.name);
    av.textContent = p.name.slice(0, 1).toUpperCase();
    const nm = document.createElement("span");
    nm.className = "name";
    nm.textContent = p.id === state.me ? `${p.name} (você)` : p.name;
    li.append(av, nm);
    if (p.live) {
      const b = document.createElement("span");
      b.className = "live-badge";
      b.textContent = "AO VIVO";
      li.append(b);
      if (p.id !== state.me) {
        const btn = document.createElement("button");
        const on = state.watching?.id === p.id;
        btn.textContent = on ? "Parar" : "Assistir";
        btn.onclick = () => (on ? stopWatching() : watch(p.id));
        li.append(btn);
      }
    }
    ul.append(li);
  }
}

// ---------- sharing ----------

// Same drawings as WebSpeak3's screen / screenStop icons.
const SCREEN_ICON = "M3 4h18v12H3zM8 20h8M12 16v4";
const SCREEN_STOP_ICON = "M3 4h18v12H3zM8 20h8M12 16v4M9 7l6 6M15 7l-6 6";

function setShareButton(live) {
  const btn = $("share-btn");
  btn.querySelector("path").setAttribute("d", live ? SCREEN_STOP_ICON : SCREEN_ICON);
  btn.querySelector("span").textContent = live ? "Parar transmissão" : "Compartilhar tela";
  btn.classList.toggle("primary", !live);
  btn.classList.toggle("stop", live);
}

$("share-btn").onclick = () => {
  if (state.media) {
    stopShare();
    return;
  }
  connectHelper();
  updateHelperStatus();
  loadShareChoice();
  $("share-dialog").showModal();
};

$("share-dialog").addEventListener("close", () => {
  if ($("share-dialog").returnValue === "go") void startShare();
});

async function startShare() {
  saveShareChoice();
  const q = { ...chosenQuality() };
  state.opts = { pointers: $("share-pointers").checked, control: $("share-control").checked };
  const video = {};
  if (q.height) video.height = { ideal: q.height, max: q.height };
  if (q.fps) video.frameRate = { ideal: q.fps, max: q.fps };
  let media;
  try {
    media = await navigator.mediaDevices.getDisplayMedia({ video, audio: $("share-audio").checked });
  } catch (err) {
    if (err?.name !== "NotAllowedError") notice(`Não foi possível capturar a tela: ${err?.message ?? err}`);
    return;
  }
  for (const t of media.getVideoTracks()) t.contentHint = q.hint;
  const got = media.getVideoTracks()[0]?.getSettings() ?? {};
  if (!q.kbps) q.kbps = autoKbps(got.width || 1920, got.height || 1080, got.frameRate || q.fps || 30);
  $("share-info").textContent = got.width
    ? ` · ${got.width}×${got.height} · ${Math.round(got.frameRate || q.fps)} fps · ${(q.kbps / 1000).toLocaleString("pt-BR")} Mbps`
    : "";
  for (const t of media.getTracks()) t.onended = () => stopShare();
  state.media = media;
  state.quality = q;
  $("preview").srcObject = media;
  $("self-preview").hidden = false;
  setShareButton(true);
  send({ t: "live", on: true });
  renderPeople();
  updateViewerCount();
}

function stopShare() {
  if (!state.media) return;
  endControl("stopped");
  clearPrompt();
  for (const id of [...state.viewers.keys()]) dropViewer(id);
  for (const t of state.media.getTracks()) t.stop();
  state.media = null;
  $("preview").srcObject = null;
  $("self-preview").hidden = true;
  setShareButton(false);
  send({ t: "live", on: false });
  renderPeople();
}

function updateViewerCount() {
  const n = state.viewers.size;
  $("viewer-count").textContent = `${n} assistindo`;
}

async function openToViewer(id) {
  dropViewer(id);
  const pc = new RTCPeerConnection({ iceServers: state.ice });
  const v = { pc, dc: null, pending: [], answered: false };
  state.viewers.set(id, v);
  for (const t of state.media.getTracks()) pc.addTrack(t, state.media);
  v.dc = pc.createDataChannel("ctl", { ordered: true });
  v.dc.onmessage = (e) => onControlInput(id, e.data);
  pc.onicecandidate = (e) => e.candidate && signal(id, { k: "ice", c: e.candidate.toJSON() });
  pc.onconnectionstatechange = () => {
    if (["failed", "closed"].includes(pc.connectionState) && state.viewers.get(id)?.pc === pc) dropViewer(id);
  };
  const offer = await pc.createOffer();
  await pc.setLocalDescription(offer);
  // Keep the resolution the streamer picked; cap the bitrate.
  for (const s of pc.getSenders()) {
    if (s.track?.kind !== "video") continue;
    const p = s.getParameters();
    p.degradationPreference = "maintain-resolution";
    if (!p.encodings?.length) p.encodings = [{}];
    for (const enc of p.encodings) enc.maxBitrate = state.quality.kbps * 1000;
    await s.setParameters(p).catch(() => {});
  }
  signal(id, { k: "offer", sdp: offer.sdp, marks: marksInVideo() });
  updateViewerCount();
}

function dropViewer(id) {
  if (state.controller === id) endControl("left", false);
  if (state.prompt?.id === id) clearPrompt();
  const v = state.viewers.get(id);
  if (!v) return;
  state.viewers.delete(id);
  v.pc.close();
  updateViewerCount();
}

// ---------- watching ----------

function watch(id) {
  stopWatching();
  state.watching = { id, pc: null, dc: null, pending: [], remoteSet: false };
  signal(id, { k: "watch" });
  $("stage-empty").hidden = true;
  $("stage-wrap").hidden = false;
  $("stage-title").textContent = `${nameOf(id)} · conectando…`;
  setPointMode(false);
  setCtl("off");
  renderPeople();
}

function stopWatching(reason) {
  const w = state.watching;
  if (!w) return;
  if (state.ctl !== "off") signal(w.id, { k: "ctlStop" });
  setCtl("off");
  signal(w.id, { k: "unwatch" });
  w.pc?.close();
  state.watching = null;
  $("remote").srcObject = null;
  $("stage-wrap").hidden = true;
  $("stage-empty").hidden = false;
  if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
  renderPeople();
  if (reason) notice(reason, { timeout: 5000 });
}

async function acceptOffer(sdp) {
  const w = state.watching;
  const pc = new RTCPeerConnection({ iceServers: state.ice });
  w.pc = pc;
  pc.ontrack = (e) => {
    $("remote").srcObject = e.streams[0] ?? new MediaStream([e.track]);
    $("stage-title").textContent = nameOf(w.id);
    $("tool-sound").hidden = !($("remote").srcObject.getAudioTracks().length > 0);
  };
  pc.ondatachannel = (e) => (w.dc = e.channel);
  pc.onicecandidate = (e) => e.candidate && signal(w.id, { k: "ice", c: e.candidate.toJSON() });
  pc.onconnectionstatechange = () => {
    if (pc.connectionState === "failed" && state.watching === w) stopWatching("Não foi possível conectar à transmissão.");
  };
  await pc.setRemoteDescription({ type: "offer", sdp });
  w.remoteSet = true;
  for (const c of w.pending.splice(0)) await pc.addIceCandidate(c).catch(() => {});
  const answer = await pc.createAnswer();
  await pc.setLocalDescription(answer);
  signal(w.id, { k: "answer", sdp: answer.sdp });
}

// ---------- signaling ----------

async function onSignal(from, d) {
  if (!d || typeof d.k !== "string") return;
  const viewer = state.viewers.get(from);
  const w = state.watching?.id === from ? state.watching : null;
  switch (d.k) {
    // We stream:
    case "watch":
      if (!state.media) signal(from, { k: "notLive" });
      else await openToViewer(from).catch(() => dropViewer(from));
      break;
    case "unwatch":
      dropViewer(from);
      break;
    case "answer":
      if (!viewer || typeof d.sdp !== "string") return;
      await viewer.pc.setRemoteDescription({ type: "answer", sdp: d.sdp });
      viewer.answered = true;
      for (const c of viewer.pending.splice(0)) await viewer.pc.addIceCandidate(c).catch(() => {});
      break;
    case "ctlRequest":
      onControlRequest(from);
      break;
    // We watch:
    case "offer":
      if (w) w.marksInVideo = !!d.marks;
      if (w && typeof d.sdp === "string") await acceptOffer(d.sdp).catch(() => stopWatching("Falha ao conectar."));
      break;
    case "marks":
      if (w) w.marksInVideo = !!d.on;
      break;
    case "notLive":
      if (w) stopWatching("Essa pessoa não está transmitindo.");
      break;
    case "ctlGranted":
      if (w && state.ctl === "requesting") setCtl("active");
      break;
    case "ctlDeny":
      if (w) {
        setCtl("off");
        const why = { busy: "Outra pessoa já está no controle.", unavailable: "O controle remoto não está disponível nesta transmissão (precisa do ScreenShare aberto na bandeja e da tela inteira compartilhada)." };
        notice(why[d.reason] ?? "O pedido de controle foi recusado.", { timeout: 7000 });
      }
      break;
    // Both:
    case "ctlStop":
      if (viewer && state.controller === from) endControl("viewer", false);
      else if (viewer && state.prompt?.id === from) clearPrompt();
      else if (w && state.ctl !== "off") {
        setCtl("off");
        notice(d.reason === "esc" ? "Quem transmite encerrou o controle (Esc)." : "O controle remoto terminou.", { timeout: 6000 });
      }
      break;
    case "ice": {
      const c = d.c;
      if (!c || typeof c.candidate !== "string") return;
      if (viewer) {
        if (viewer.answered) await viewer.pc.addIceCandidate(c).catch(() => {});
        else viewer.pending.push(c);
      } else if (w) {
        if (w.remoteSet) await w.pc.addIceCandidate(c).catch(() => {});
        else w.pending.push(c);
      }
      break;
    }
  }
}

// ---------- pointers ----------

// Same drawing as the "Apontar" button.
const POINTER_ICON = "M5 3l6 17 2.5-7.5L21 10z";

/** The mouse while pointing: the arrow in the colour others see us in. Its
 *  tip is at 7,4. Browsers that refuse the image get the crosshair. */
function pointCursor() {
  const c = hexOf(state.name);
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="34" height="34" viewBox="0 0 24 24" stroke-linecap="round" stroke-linejoin="round"><path d="${POINTER_ICON}" fill="none" stroke="#000" stroke-opacity=".55" stroke-width="4.5"/><path d="${POINTER_ICON}" fill="${c}" fill-opacity=".35" stroke="${c}" stroke-width="2"/></svg>`;
  return `url("data:image/svg+xml,${encodeURIComponent(svg)}") 7 4, crosshair`;
}

function setPointMode(on) {
  state.pointMode = on;
  if (on) $("stage-wrap").style.setProperty("--point-cursor", pointCursor());
  $("tool-point").classList.toggle("on", on);
  $("stage-wrap").classList.toggle("pointing", on && state.ctl !== "active");
}

$("tool-point").onclick = () => setPointMode(!state.pointMode);

$("remote").addEventListener("click", (e) => {
  if (!state.watching || state.ctl === "active") return;
  if (!state.pointMode) return;
  const at = fraction($("remote"), e.clientX, e.clientY);
  if (at) send({ t: "ping", stream: state.watching.id, x: at.x, y: at.y });
});

/** Our helper's circles are already in the video we send: a whole screen is
 *  shared and the helper says it draws into it. The page then adds none. */
function marksInVideo() {
  return !!(state.opts?.pointers && state.helperInfo?.marksInVideo
    && state.media?.getVideoTracks()[0]?.getSettings().displaySurface === "monitor");
}

function announceMarks() {
  if (!state.media) return;
  for (const id of state.viewers.keys()) signal(id, { k: "marks", on: marksInVideo() });
}

function showPing(stream, x, y, from) {
  const name = nameOf(from);
  const targets = [];
  if (stream === state.watching?.id && !state.watching.marksInVideo) targets.push([$("remote"), $("remote-pings")]);
  if (stream === state.me && state.media) {
    if (!marksInVideo() || from === state.me) targets.push([$("preview"), $("preview-pings")]);
    if (from !== state.me && state.opts.pointers) helperSend({ type: "overlay", x, y, name, color: hexOf(name), ...shareShape() });
  }
  for (const [video, layer] of targets) {
    const box = contentRect(video);
    if (!box) continue;
    Object.assign(layer.style, { left: `${box.left}px`, top: `${box.top}px`, width: `${box.width}px`, height: `${box.height}px` });
    const el = document.createElement("span");
    el.className = "ping";
    el.style.left = `${x * 100}%`;
    el.style.top = `${y * 100}%`;
    el.style.setProperty("--c", colorOf(name));
    el.innerHTML = '<span class="ping-dot"></span><span class="ping-name"></span>';
    el.lastChild.textContent = name;
    layer.append(el);
    setTimeout(() => el.remove(), 3000);
  }
}

/** Shape and thumbnail of what we share, for the helper to find the monitor. */
function shareShape() {
  const track = state.media?.getVideoTracks()[0];
  const s = track?.getSettings() ?? {};
  return { aspect: s.width && s.height ? s.width / s.height : 0, thumb: thumbOf($("preview")) };
}

// ---------- helper (local app) ----------

let helperRetry = 0;
function connectHelper() {
  if (state.helper) return;
  let ws;
  try {
    ws = new WebSocket(HELPER_URL);
  } catch {
    return;
  }
  state.helper = ws;
  ws.onmessage = (e) => {
    let m;
    try {
      m = JSON.parse(e.data);
    } catch {
      return;
    }
    if (m.type === "hello") {
      state.helperInfo = m;
      updateHelperStatus();
      announceMarks();
    } else if (m.type === "control") {
      state.helperReply?.(!!m.on, m.reason);
    } else if (m.type === "controlEnded") {
      endControl(m.reason === "esc" ? "esc" : "stopped");
    }
  };
  ws.onclose = () => {
    if (state.helper === ws) {
      state.helper = null;
      state.helperInfo = null;
      updateHelperStatus();
      announceMarks();
      endControl("stopped");
      clearTimeout(helperRetry);
      helperRetry = setTimeout(connectHelper, 5000);
    }
  };
}

function helperSend(msg) {
  if (state.helper?.readyState === WebSocket.OPEN) state.helper.send(JSON.stringify(msg));
}

function updateHelperStatus() {
  const el = $("helper-status");
  const h = state.helperInfo;
  if (!h) {
    el.className = "muted small";
    el.textContent = "ScreenShare (bandeja) não encontrado neste computador: marcações e controle remoto ficam desligados.";
  } else {
    el.className = "small helper-ok";
    el.textContent = `ScreenShare ${h.version} conectado${h.overlay ? " · marcações" : ""}${h.control ? " · controle remoto" : ""}.`;
  }
}

// ---------- remote control: streamer side ----------

function clearPrompt() {
  state.prompt?.el.remove();
  state.prompt = null;
}

function onControlRequest(from) {
  const surface = state.media?.getVideoTracks()[0]?.getSettings().displaySurface;
  if (!state.viewers.has(from) || !state.opts.control || !state.helperInfo?.control || surface !== "monitor") {
    signal(from, { k: "ctlDeny", reason: "unavailable" });
    return;
  }
  if (state.controller != null || state.prompt) {
    signal(from, { k: "ctlDeny", reason: "busy" });
    return;
  }
  const el = notice(`🖱️ ${nameOf(from)} pede para controlar seu mouse e teclado na tela compartilhada.`, {
    actions: [
      { label: "Permitir", strong: true, onClick: () => void allowControl(from) },
      {
        label: "Recusar",
        onClick: () => {
          clearPrompt();
          signal(from, { k: "ctlDeny", reason: "denied" });
        },
      },
    ],
  });
  state.prompt = { id: from, el };
}

async function allowControl(id) {
  clearPrompt();
  const ok = await new Promise((resolve) => {
    const timer = setTimeout(() => {
      state.helperReply = null;
      resolve(false);
    }, 4000);
    state.helperReply = (on) => {
      clearTimeout(timer);
      state.helperReply = null;
      resolve(on);
    };
    helperSend({ type: "control", on: true, label: `${nameOf(id)} está controlando este PC – aperte Esc para parar`, ...shareShape() });
  });
  if (!ok || !state.viewers.has(id)) {
    if (ok) helperSend({ type: "control", on: false });
    signal(id, { k: "ctlDeny", reason: "unavailable" });
    if (!ok) notice("Não foi possível iniciar o controle remoto: o ScreenShare da bandeja não respondeu.", { timeout: 7000 });
    return;
  }
  state.controller = id;
  signal(id, { k: "ctlGranted" });
  state.controlNotice = notice(`🖱️ ${nameOf(id)} está controlando seu mouse e teclado. Aperte Esc no seu teclado para parar a qualquer momento.`, {
    red: true,
    actions: [{ label: "Parar controle", onClick: () => endControl("streamer") }],
  });
}

function endControl(reason, notify = true) {
  const id = state.controller;
  if (id == null) return;
  state.controller = null;
  helperSend({ type: "control", on: false });
  if (notify) signal(id, { k: "ctlStop", reason });
  state.controlNotice?.remove();
  state.controlNotice = null;
}

const CODE = /^[A-Za-z0-9]{1,24}$/;
const unit = (v) => typeof v === "number" && v >= 0 && v <= 1;

function onControlInput(from, raw) {
  if (state.controller !== from) return;
  let v;
  try {
    v = JSON.parse(raw);
  } catch {
    return;
  }
  let msg = null;
  if (v.t === "m" && unit(v.x) && unit(v.y)) msg = { t: "m", x: v.x, y: v.y };
  else if (v.t === "b" && [0, 1, 2].includes(v.b) && typeof v.d === "boolean" && unit(v.x) && unit(v.y)) msg = { t: "b", b: v.b, d: v.d, x: v.x, y: v.y };
  else if (v.t === "w" && Number.isFinite(v.dx) && Number.isFinite(v.dy)) msg = { t: "w", dx: v.dx, dy: v.dy };
  else if (v.t === "k" && typeof v.c === "string" && CODE.test(v.c) && typeof v.d === "boolean") msg = { t: "k", c: v.c, d: v.d };
  if (msg) helperSend({ type: "input", ...msg });
}

// ---------- remote control: viewer side ----------

$("tool-control").onclick = () => {
  const w = state.watching;
  if (!w) return;
  if (state.ctl === "off") {
    signal(w.id, { k: "ctlRequest" });
    setCtl("requesting");
  } else {
    signal(w.id, { k: "ctlStop" });
    setCtl("off");
  }
};

let releaseCapture = null;

function setCtl(s) {
  state.ctl = s;
  const btn = $("tool-control");
  btn.classList.toggle("on", s !== "off");
  btn.title = s === "active" ? "Devolver o controle" : s === "requesting" ? "Aguardando permissão – clique para cancelar" : "Pedir para controlar mouse e teclado";
  $("control-badge").hidden = s !== "active";
  $("stage-wrap").classList.toggle("controlling", s === "active");
  $("stage-wrap").classList.toggle("pointing", state.pointMode && s !== "active");
  releaseCapture?.();
  releaseCapture = s === "active" ? captureInput() : null;
}

function wheelUnits(delta, mode) {
  const px = mode === 1 ? delta * 40 : mode === 2 ? delta * 800 : delta;
  return Math.round(Math.max(-1200, Math.min(1200, px * 1.2)));
}

/** Sends the mouse (on the picture) and keyboard (while focused) to the streamer. */
function captureInput() {
  const wrap = $("stage-wrap");
  const video = $("remote");
  const out = (m) => {
    const dc = state.watching?.dc;
    if (dc?.readyState === "open") dc.send(JSON.stringify(m));
  };
  const held = new Set();
  let pending = null;
  let frame = 0;
  const onMove = (e) => {
    const at = fraction(video, e.clientX, e.clientY, true);
    if (!at) return;
    pending = at;
    if (!frame)
      frame = requestAnimationFrame(() => {
        frame = 0;
        if (pending) out({ t: "m", ...pending });
        pending = null;
      });
  };
  const btn = (b) => (b === 1 ? 1 : b === 2 ? 2 : 0);
  const onDown = (e) => {
    const at = fraction(video, e.clientX, e.clientY);
    if (!at) return;
    e.preventDefault();
    wrap.focus({ preventScroll: true });
    video.setPointerCapture(e.pointerId);
    out({ t: "b", b: btn(e.button), d: true, ...at });
  };
  const onUp = (e) => {
    const at = fraction(video, e.clientX, e.clientY, true);
    if (!at) return;
    e.preventDefault();
    out({ t: "b", b: btn(e.button), d: false, ...at });
  };
  const onWheel = (e) => {
    e.preventDefault();
    out({ t: "w", dx: wheelUnits(e.deltaX, e.deltaMode), dy: wheelUnits(e.deltaY, e.deltaMode) });
  };
  const onKey = (e) => {
    if (!CODE.test(e.code)) return;
    e.preventDefault();
    e.stopPropagation();
    const down = e.type === "keydown";
    if (down) held.add(e.code);
    else if (!held.delete(e.code)) return;
    out({ t: "k", c: e.code, d: down });
  };
  const releaseKeys = () => {
    for (const c of held) out({ t: "k", c, d: false });
    held.clear();
  };
  const noMenu = (e) => e.preventDefault();
  const lockKeys = () => {
    if (document.fullscreenElement === wrap) navigator.keyboard?.lock?.().catch(() => {});
    else navigator.keyboard?.unlock?.();
  };
  video.addEventListener("pointermove", onMove);
  video.addEventListener("pointerdown", onDown);
  video.addEventListener("pointerup", onUp);
  video.addEventListener("wheel", onWheel, { passive: false });
  video.addEventListener("contextmenu", noMenu);
  wrap.addEventListener("keydown", onKey);
  wrap.addEventListener("keyup", onKey);
  wrap.addEventListener("blur", releaseKeys);
  document.addEventListener("fullscreenchange", lockKeys);
  wrap.focus({ preventScroll: true });
  lockKeys();
  return () => {
    cancelAnimationFrame(frame);
    releaseKeys();
    video.removeEventListener("pointermove", onMove);
    video.removeEventListener("pointerdown", onDown);
    video.removeEventListener("pointerup", onUp);
    video.removeEventListener("wheel", onWheel);
    video.removeEventListener("contextmenu", noMenu);
    wrap.removeEventListener("keydown", onKey);
    wrap.removeEventListener("keyup", onKey);
    wrap.removeEventListener("blur", releaseKeys);
    document.removeEventListener("fullscreenchange", lockKeys);
    navigator.keyboard?.unlock?.();
  };
}

// ---------- stage tools ----------

// Line icons of the live toolbar (same drawings as WebSpeak3's stream bar).
const SOUND_ON = "M11 5L6 9H3v6h3l5 4zM15.5 8.5a5 5 0 0 1 0 7M18.5 5.5a9 9 0 0 1 0 13";
const SOUND_OFF = "M11 5L6 9H3v6h3l5 4zM22 9l-6 6M16 9l6 6";
$("tool-sound").onclick = () => {
  const v = $("remote");
  v.muted = !v.muted;
  const sound = $("tool-sound");
  sound.querySelector("path").setAttribute("d", v.muted ? SOUND_OFF : SOUND_ON);
  sound.title = v.muted ? "Ativar som" : "Silenciar";
  sound.setAttribute("aria-label", sound.title);
};
$("tool-full").onclick = () => {
  if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
  else $("stage-wrap").requestFullscreen?.().catch(() => {});
};
$("tool-close").onclick = () => stopWatching();

// ---------- start ----------

window.addEventListener("beforeunload", () => {
  stopShare();
  stopWatching();
});

const savedName = localStorage.getItem("ss:name");
if (roomFromPath() && savedName) join(roomFromPath().toLowerCase(), savedName);
else showLobby();
