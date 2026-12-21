// ScreenShare page: rooms, screen sharing (WebRTC, one peer connection per
// viewer), pointers, and remote control through the local helper.
//
// Signaling goes through the server's /ws as {t:"signal",to,data}; `data.k`:
//   viewer -> streamer  watch | unwatch | answer | ice | ctlRequest | ctlStop
//   streamer -> viewer  offer | marks | board | draw | chat | pause | ice | notLive | ctlGranted | ctlDeny | ctlStop
// Remote-control input travels on the "ctl" data channel the streamer opens on
// each viewer's connection, and is only acted on for the viewer in control.
// A shared folder is listed over the "files" channel of the same connection,
// and each download is a "get" channel the viewer opens: see "shared folder".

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
const SHARE_CHAT_KEY = "ss:share-chat";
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
  $("share-chat").checked = localStorage.getItem(SHARE_CHAT_KEY) === "1";
}

function saveShareChoice() {
  const out = {};
  for (const id of SHARE_FIELDS) out[id] = $(id).value;
  localStorage.setItem("ss:share", JSON.stringify(out));
  localStorage.setItem(SHARE_CHAT_KEY, $("share-chat").checked ? "1" : "0");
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
  opts: { pointers: true, board: true, control: true, chat: false },
  controller: null,
  prompt: null, // { id, el }
  folder: null, // the shared folder's FileSystemDirectoryHandle
  controlNotice: null,
  paused: false,
  thumb: undefined, // of the screen before the pause: the stream is black since
  // Watching
  watching: null, // { id, pc, dc, pending, remoteSet }
  pointMode: false,
  drawMode: false,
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

const MOUSE_ICON = "M12 3a6 6 0 0 0-6 6v6a6 6 0 0 0 12 0V9a6 6 0 0 0-6-6zM12 7v4";
const CLOSE_ICON = "M6 6l12 12M18 6L6 18";

/** A line icon, like those written out in index.html. */
function iconOf(d, size = 18) {
  const NS = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(NS, "svg");
  const attrs = { class: "icon", viewBox: "0 0 24 24", width: size, height: size, fill: "none", stroke: "currentColor", "stroke-width": 2, "stroke-linecap": "round", "stroke-linejoin": "round", "aria-hidden": "true" };
  for (const [k, v] of Object.entries(attrs)) svg.setAttribute(k, v);
  const path = document.createElementNS(NS, "path");
  path.setAttribute("d", d);
  svg.append(path);
  return svg;
}

function notice(text, { red = false, actions = [], timeout = 0, icon = "" } = {}) {
  const el = document.createElement("div");
  el.className = "notice" + (red ? " red" : "");
  const span = document.createElement("span");
  if (icon) span.append(iconOf(icon));
  const words = document.createElement("span");
  words.textContent = text;
  span.append(words);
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
    b.append(iconOf(CLOSE_ICON, 14));
    b.title = "Fechar";
    b.setAttribute("aria-label", "Fechar");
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
      state.upload = m.upload;
      state.ice = m.ice ?? [];
      state.peers = new Map(m.peers.map((p) => [p.id, p]));
      $("lobby").hidden = true;
      $("room").hidden = false;
      $("room-title").textContent = state.room;
      updateTitle();
      renderPeople(); // first: its height decides the chat's, which then scrolls to the end
      for (const c of m.chat ?? []) addChat(c, true);
      chatMore = !!m.more;
      loadOlder();
      break;
    case "joined":
      state.peers.set(m.peer.id, m.peer);
      renderPeople();
      break;
    case "left":
      state.peers.delete(m.id);
      if (state.watching?.id === m.id) stopWatching("A transmissão terminou.");
      dropViewer(m.id);
      eraseStrokes(state.me, m.id);
      eraseStrokes(state.watching?.id, m.id);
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
    case "chat":
      addChat(m);
      break;
    case "history":
      addOlder(m);
      break;
    case "draw":
      addStroke(m.stream, m.from, m.stroke, m.pts);
      break;
    case "clear":
      eraseStrokes(m.stream, m.from === m.stream ? null : m.from);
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
        btn.className = on ? "with-icon stop" : "with-icon";
        btn.append(iconOf(on ? SCREEN_STOP_ICON : SCREEN_ICON, 16), on ? "Parar" : "Assistir");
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
  $("pause-btn").hidden = !live;
}

$("share-btn").onclick = async () => {
  if (state.media) {
    stopShare();
    return;
  }
  connectHelper();
  // The local app answers at once: wait a moment, rather than flash the
  // "not found" message at those who have it.
  for (let i = 0; i < 15 && !state.helperInfo; i++) await new Promise((r) => setTimeout(r, 20));
  if (state.media || $("share-dialog").open) return; // clicked twice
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
  state.opts = { pointers: $("share-pointers").checked, board: $("share-board").checked, control: $("share-control").checked, chat: $("share-chat").checked };
  const video = {};
  if (q.height) video.height = { ideal: q.height, max: q.height };
  if (q.fps) video.frameRate = { ideal: q.fps, max: q.fps };
  let media;
  try {
    // Sound can only be captured from the start: always ask for it, and send
    // silence while the option is off, so it can be turned on later.
    media = await navigator.mediaDevices.getDisplayMedia({ video, audio: true });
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
  showLiveOptions();
  $("preview").srcObject = media;
  $("self-preview").hidden = false;
  setShareButton(true);
  send({ t: "live", on: true });
  renderPeople();
  updateViewerCount();
}

// The same options of the dialog, over the preview, changed while live.
const LIVE_OPTIONS = ["audio", "pointers", "board", "control", "chat"];

/** Shows an option's state on its button. */
function setLiveButton(o, on) {
  const btn = $(`live-${o}`);
  btn.classList.toggle("on", on);
  btn.setAttribute("aria-pressed", on);
  btn.title = `${btn.getAttribute("aria-label")}: ${on ? "ligado" : "desligado"}`;
  if (o === "audio") btn.querySelector("path").setAttribute("d", on ? SOUND_ON : SOUND_OFF);
  if (o === "pointers" || o === "board" || o === "control") {
    btn.disabled = $(`share-${o}`).disabled;
    if (btn.disabled) btn.title = `${btn.getAttribute("aria-label")}: abra o ScreenShare neste computador para usar`;
  }
}

function showLiveOptions() {
  for (const o of LIVE_OPTIONS) setLiveButton(o, $(`share-${o}`).checked);
  const sound = state.media.getAudioTracks();
  for (const t of sound) t.enabled = $("share-audio").checked && !state.paused;
  // The browser, or the person in its picker, may leave the sound out.
  $("live-audio").disabled = !sound.length;
  if (!sound.length) {
    setLiveButton("audio", false);
    $("live-audio").title = "O som não foi incluído na captura. Compartilhe de novo e marque o áudio na janela do navegador.";
  }
}

const applyLive = {
  audio(on) {
    for (const t of state.media.getAudioTracks()) t.enabled = on && !state.paused;
  },
  pointers(on) {
    state.opts.pointers = on;
    // Off: viewers' pages go on showing the marks over the video.
    if (on) redrawOnScreen();
    else helperSend({ type: "clear" });
    announceMarks();
  },
  board(on) {
    state.opts.board = on;
    for (const id of state.viewers.keys()) signal(id, { k: "draw", on });
    if (!on) send({ t: "clear", stream: state.me });
  },
  control(on) {
    state.opts.control = on;
    if (on) return;
    if (state.prompt) signal(state.prompt.id, { k: "ctlDeny", reason: "denied" });
    clearPrompt();
    endControl("streamer");
  },
  chat(on) {
    state.opts.chat = on;
    localStorage.setItem(SHARE_CHAT_KEY, on ? "1" : "0");
    if (!on) helperSend({ type: "chatClear" });
    announceChat();
  },
};

for (const o of LIVE_OPTIONS)
  $(`live-${o}`).onclick = () => {
    if (!state.media) return;
    const on = !$(`live-${o}`).classList.contains("on");
    setLiveButton(o, on);
    $(`share-${o}`).checked = on; // the dialog opens the same next time
    applyLive[o](on);
  };

function stopShare() {
  if (!state.media) return;
  endControl("stopped");
  clearPrompt();
  shareFolder(null);
  if (files.host) $("files-dialog").close();
  setPaused(false);
  for (const id of [...state.viewers.keys()]) dropViewer(id);
  for (const t of state.media.getTracks()) t.stop();
  eraseStrokes(state.me, null);
  helperSend({ type: "chatClear" });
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
  const v = { pc, dc: null, pending: [], answered: false, files: null, unsub: null, transfers: new Set(), pace: null };
  state.viewers.set(id, v);
  for (const t of state.media.getTracks()) pc.addTrack(t, state.media);
  v.dc = pc.createDataChannel("ctl", { ordered: true });
  v.dc.onmessage = (e) => onControlInput(id, e.data);
  v.files = pc.createDataChannel("files", { ordered: true });
  v.files.onopen = () => state.folder && tellFolder(v);
  v.files.onmessage = (e) => onFilesRequest(v, e.data);
  pc.ondatachannel = (e) => serveFile(v, e.channel);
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
  signal(id, { k: "offer", sdp: offer.sdp, marks: marksInVideo(), chat: chatForViewers(), draw: state.opts.board, paused: state.paused });
  sendBoard(id);
  updateViewerCount();
}

function dropViewer(id) {
  if (state.controller === id) endControl("left", false);
  if (state.prompt?.id === id) clearPrompt();
  const v = state.viewers.get(id);
  if (!v) return;
  state.viewers.delete(id);
  stopServing(v);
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
  setDrawMode(false);
  remoteBoard.erase(null);
  setCtl("off");
  renderPeople();
}

function stopWatching(reason) {
  const w = state.watching;
  if (!w) return;
  if (state.ctl !== "off") signal(w.id, { k: "ctlStop" });
  setCtl("off");
  showPaused(false);
  signal(w.id, { k: "unwatch" });
  onFolder(w, null);
  w.pc?.close();
  setDrawMode(false);
  remoteBoard.erase(null);
  showChatOverlay(false);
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
  pc.ondatachannel = (e) => {
    if (e.channel.label !== "files") {
      w.dc = e.channel;
      return;
    }
    w.files = e.channel;
    w.files.onmessage = (m) => onFilesMessage(w, m.data);
  };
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
      if (w) showChatOverlay(!!d.chat);
      if (w) allowDrawing(d.draw !== false);
      if (w) showPaused(!!d.paused);
      if (w && typeof d.sdp === "string") await acceptOffer(d.sdp).catch(() => stopWatching("Falha ao conectar."));
      break;
    case "marks":
      if (w) w.marksInVideo = !!d.on;
      break;
    case "chat":
      if (w) showChatOverlay(!!d.on);
      break;
    case "draw":
      if (w) allowDrawing(!!d.on);
      break;
    case "pause":
      if (w) showPaused(!!d.on);
      break;
    case "board":
      if (w && Array.isArray(d.strokes)) for (const s of d.strokes) remoteBoard.add(s.from, s.stroke, s.pts, s.color);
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
        const why = { paused: "A transmissão está pausada.", busy: "Outra pessoa já está no controle.", unavailable: "O controle remoto não está disponível nesta transmissão (precisa do ScreenShare aberto na bandeja e da tela inteira compartilhada)." };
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

// ---------- chat ----------

const CHAT_LINES = 300;
const CHAT_BURST = 6; // in 3 s; the server drops more than 8
let unread = 0;
let chatSent = [];

function updateTitle() {
  document.title = `${state.paused ? "⏸ " : ""}${unread ? `(${unread}) ` : ""}${state.room} – ScreenShare`;
}

/** The text as nodes, with http(s):// and www. addresses as links. */
function withLinks(text) {
  const out = [];
  let end = 0;
  for (const m of text.matchAll(/\b(?:https?:\/\/|www\.)[^\s<>"]+/gi)) {
    // Punctuation after an address belongs to the sentence; so does a ")"
    // that the address didn't open.
    let url = m[0].replace(/[.,;:!?'*]+$/, "");
    while (url.endsWith(")") && url.split(")").length > url.split("(").length) url = url.slice(0, -1).replace(/[.,;:!?'*]+$/, "");
    const href = /^www\./i.test(url) ? `https://${url}` : url;
    if (!URL.canParse(href)) continue;
    const a = document.createElement("a");
    a.href = href;
    a.target = "_blank"; // leaving the page would end the call
    a.rel = "noopener noreferrer";
    a.textContent = url;
    out.push(text.slice(end, m.index), a);
    end = m.index + url.length;
  }
  out.push(text.slice(end));
  return out;
}

/** One message as shown in the panel. */
function chatLine({ n, name, text, at, img }) {
  const el = document.createElement("div");
  el.className = "chat-msg";
  el.dataset.n = n;
  el.style.setProperty("--c", colorOf(name));
  const who = document.createElement("b");
  who.textContent = name;
  const when = document.createElement("time");
  const day = new Date(at).toDateString() === new Date().toDateString() ? {} : { day: "2-digit", month: "2-digit" };
  when.textContent = new Date(at).toLocaleString("pt-BR", { ...day, hour: "2-digit", minute: "2-digit" });
  const body = document.createElement("span");
  body.append(...withLinks(text));
  el.append(who, when, body);
  if (img) el.append(chatImage(img, name));
  return el;
}

function addChat(m, old = false) {
  const { from, name, text, img } = m;
  const log = $("chat-log");
  $("chat-empty")?.remove();
  // Where only words fit: over the picture and on the streamer's screen.
  const words = !img ? text : text ? `[imagem] ${text}` : "enviou uma imagem";
  log.append(chatLine(m));
  // Follow new messages, unless the person scrolled up to read.
  if (from === state.me) chatFollow = true;
  if (chatFollow) {
    while (log.childElementCount > CHAT_LINES) {
      log.firstElementChild.remove();
      chatMore = true; // scrolling up brings it back
    }
    log.scrollTop = log.scrollHeight;
  }
  if (!old) addToOverlay(name, words);
  if (!old && chatOnScreen()) helperSend({ type: "chat", name, text: words, color: hexOf(name), ...shareShape() });
  // The streamer is usually in another window: count on the tab's title.
  if (!old && document.hidden) {
    unread++;
    updateTitle();
  }
}

// ---------- chat images ----------

const IMAGE_MAX_BYTES = 1000 * 1000; // the server takes 1 MiB
const IMAGE_MAX_SIDE = 2560;
let attached = null; // { blob, url }: pasted, not sent yet
let chatSending = false;

/** The small picture in a message; a click opens it. */
function chatImage({ id, w, h }, name) {
  const btn = document.createElement("button");
  btn.type = "button";
  btn.className = "chat-img";
  btn.title = "Abrir imagem";
  btn.setAttribute("aria-label", `Abrir imagem de ${name}`);
  const img = document.createElement("img");
  img.width = w; // known in advance: the log doesn't jump when it loads
  img.height = h;
  img.alt = "";
  img.src = `/img/${encodeURIComponent(id)}`;
  img.onerror = () => {
    const gone = document.createElement("span");
    gone.className = "muted small";
    gone.textContent = "Imagem não está mais disponível.";
    btn.replaceWith(gone);
  };
  btn.append(img);
  btn.onclick = () => {
    $("lightbox-img").src = img.src;
    $("lightbox-img").alt = `Imagem enviada por ${name}`;
    $("lightbox").showModal();
  };
  return btn;
}

$("lightbox").onclick = (e) => {
  if (e.target !== $("lightbox-img")) $("lightbox").close();
};
$("lightbox").addEventListener("close", () => {
  const { src } = $("lightbox-img");
  if (src.startsWith("blob:")) URL.revokeObjectURL(src); // from the shared folder
});

/** Any image the browser opens, as a WebP (or JPEG) the server takes. */
async function shrinkImage(file) {
  const bmp = await createImageBitmap(file);
  const canvas = document.createElement("canvas");
  const g = canvas.getContext("2d");
  let scale = Math.min(1, IMAGE_MAX_SIDE / Math.max(bmp.width, bmp.height));
  try {
    for (let i = 0; i < 8; i++, scale *= 0.7) {
      canvas.width = Math.max(1, Math.round(bmp.width * scale));
      canvas.height = Math.max(1, Math.round(bmp.height * scale));
      g.drawImage(bmp, 0, 0, canvas.width, canvas.height);
      for (const q of [0.9, 0.75, 0.6]) {
        let blob = await new Promise((r) => canvas.toBlob(r, "image/webp", q));
        if (blob?.type !== "image/webp") { // Safari can't write WebP
          g.globalCompositeOperation = "destination-over"; // JPEG has no transparency
          g.fillStyle = "#fff";
          g.fillRect(0, 0, canvas.width, canvas.height);
          g.globalCompositeOperation = "source-over";
          blob = await new Promise((r) => canvas.toBlob(r, "image/jpeg", q));
        }
        if (blob && blob.size <= IMAGE_MAX_BYTES) return blob;
      }
    }
  } finally {
    bmp.close();
  }
  throw new Error("image too large");
}

function attach(blob) {
  if (attached) URL.revokeObjectURL(attached.url);
  attached = blob && { blob, url: URL.createObjectURL(blob) };
  $("chat-attach").hidden = !attached;
  if (attached) $("chat-attach-img").src = attached.url;
  else $("chat-attach-img").removeAttribute("src");
}

$("chat-attach-remove").onclick = () => {
  attach(null);
  $("chat-input").focus();
};

// Ctrl+V anywhere in the room. While controlling a screen the keys go there,
// and the browser never gets to paste.
document.addEventListener("paste", async (e) => {
  if ($("room").hidden || document.querySelector("dialog[open]")) return;
  const file = [...(e.clipboardData?.files ?? [])].find((f) => f.type.startsWith("image/"));
  // Spreadsheets and the like copy a picture along with the text: text wins.
  if (!file || e.clipboardData.getData("text/plain")) return;
  e.preventDefault();
  if (chatSending) return;
  try {
    attach(await shrinkImage(file));
    $("chat-input").focus();
  } catch {
    notice("Não deu para abrir essa imagem.", { timeout: 4000 });
  }
});

/** Uploads the image and returns its id, or null after telling why not. */
async function uploadImage(blob) {
  let status = 0;
  try {
    const res = await fetch("/img", { method: "POST", headers: { "X-Upload": state.upload ?? "" }, body: blob });
    if (res.ok) return (await res.json()).id;
    status = res.status;
  } catch { /* offline */ }
  notice(status === 429 ? "Muitas imagens seguidas. Espere um instante."
    : status === 507 ? "O servidor está sem espaço para imagens agora."
    : "Não deu para enviar a imagem. Tente de novo.", { timeout: 4000 });
  return null;
}

// ---------- older messages ----------

let chatMore = false; // the server has messages older than the first one here
let chatAsked = 0; // when the pending request was made; 0: none

/** Asks for the page before the first message once the top is near. */
function loadOlder() {
  const log = $("chat-log");
  const first = Number(log.querySelector(".chat-msg")?.dataset.n);
  if (!chatMore || !first || log.scrollTop > 120 || Date.now() - chatAsked < 5000) return;
  chatAsked = Date.now();
  send({ t: "history", before: first });
}

function addOlder({ chat, more }) {
  chatAsked = 0;
  const log = $("chat-log");
  const first = log.querySelector(".chat-msg");
  // Messages may have left the top since the request: no gaps, no repeats.
  if (!first || (chat.length && chat.at(-1).n !== first.dataset.n - 1)) return;
  chatMore = more;
  // What is being read stays in place.
  const fromEnd = log.scrollHeight - log.scrollTop;
  first.before(...chat.map(chatLine));
  log.scrollTop = log.scrollHeight - fromEnd;
  loadOlder(); // still at the top on a very tall panel
}

// Scrolling up stops following; a resize of the panel must not.
let chatFollow = true;
$("chat-log").addEventListener("scroll", () => {
  const log = $("chat-log");
  chatFollow = log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  loadOlder();
});
new ResizeObserver(() => {
  if (chatFollow) $("chat-log").scrollTop = $("chat-log").scrollHeight;
}).observe($("chat-log"));

// With the streamer's "chat on my screen" option, new messages show for a few
// seconds. The helper draws them on the real screen, and so into the video,
// as it does with pointers. Without it, or when only a window is shared, each
// viewer's page draws them over the picture instead.
function chatOnScreen() {
  return !!(state.opts.chat && state.helperInfo?.chat
    && state.media?.getVideoTracks()[0]?.getSettings().displaySurface === "monitor");
}
const chatForViewers = () => !!state.opts.chat && !chatOnScreen();

function announceChat() {
  if (!state.media) return;
  for (const id of state.viewers.keys()) signal(id, { k: "chat", on: chatForViewers() });
}

function showChatOverlay(on) {
  $("chat-overlay").hidden = !on;
  if (!on) $("chat-overlay").replaceChildren();
}

function addToOverlay(name, text) {
  const layer = $("chat-overlay");
  if (layer.hidden) return;
  const el = document.createElement("div");
  el.style.setProperty("--c", colorOf(name));
  const who = document.createElement("b");
  who.textContent = name;
  el.append(who, text);
  layer.append(el);
  while (layer.childElementCount > 6) layer.firstElementChild.remove();
  setTimeout(() => el.remove(), 12000);
}

document.addEventListener("visibilitychange", () => {
  if (document.hidden || !unread) return;
  unread = 0;
  updateTitle();
});

$("chat-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const input = $("chat-input");
  const text = input.value.trim();
  if ((!text && !attached) || chatSending || state.ws?.readyState !== WebSocket.OPEN) return;
  const now = Date.now();
  chatSent = chatSent.filter((t) => now - t < 3500);
  if (chatSent.length >= CHAT_BURST) {
    notice("Muitas mensagens seguidas. Espere um instante.", { timeout: 2500 });
    return; // the text stays in the field
  }
  chatSent.push(now);
  if (attached) {
    chatSending = true;
    $("chat-attach").classList.add("sending");
    const img = await uploadImage(attached.blob);
    $("chat-attach").classList.remove("sending");
    chatSending = false;
    if (!img) return; // both stay, to try again
    attach(null);
    send({ t: "chat", text, img });
  } else {
    send({ t: "chat", text });
  }
  // Unless more was typed while the image went up.
  if (input.value.trim() === text) input.value = "";
});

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
  if (on) setDrawMode(false);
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

// ---------- whiteboard ----------
// Viewers draw on the picture; strokes stay until cleared. The page draws them
// over the video, and the streamer's helper on the real screen. There they are
// also part of the video: same place, colour and width, so one covers the other.

const PEN_ICON = "M4 20l1-4.5L16 4.5a2.1 2.1 0 0 1 3 0l.5.5a2.1 2.1 0 0 1 0 3L8.5 19zM14 6.5l3.5 3.5";
const BOARD_LINE = 0.006; // of the picture's height, as in helper/board.go
const BOARD_STROKES = 600;
const STROKE_NUMBERS = 4000; // x and y count separately
const BATCH_NUMBERS = 128;

class Board {
  constructor(video, canvas) {
    this.video = video;
    this.canvas = canvas;
    this.strokes = new Map(); // "from:stroke" -> { from, stroke, color, pts }
    this.frame = 0;
    new ResizeObserver(() => this.queue()).observe(video);
    video.addEventListener("resize", () => this.queue());
  }

  /** Appends points to a stroke; false when the board or the stroke is full. */
  add(from, stroke, pts, color = colorOf(nameOf(from))) {
    const key = `${from}:${stroke}`;
    let s = this.strokes.get(key);
    if (!s) {
      if (this.strokes.size >= BOARD_STROKES) return false;
      s = { from, stroke, color, pts: [] };
      this.strokes.set(key, s);
    }
    if (s.pts.length + pts.length > STROKE_NUMBERS) return false;
    s.pts.push(...pts);
    this.queue();
    return true;
  }

  /** Removes one person's strokes, or all with null. */
  erase(from) {
    for (const [key, s] of this.strokes) if (from === null || s.from === from) this.strokes.delete(key);
    this.queue();
  }

  has(from) {
    return [...this.strokes.values()].some((s) => s.from === from);
  }

  queue() {
    this.frame ||= requestAnimationFrame(() => {
      this.frame = 0;
      this.render();
    });
  }

  render() {
    $("tool-clear").hidden = !(state.drawMode || remoteBoard.has(state.me));
    $("board-clear-all").hidden = !previewBoard.strokes.size;
    const box = contentRect(this.video);
    const c = this.canvas;
    if (!box) {
      c.width = 0;
      return;
    }
    const dpr = window.devicePixelRatio || 1;
    Object.assign(c.style, { left: `${box.left}px`, top: `${box.top}px`, width: `${box.width}px`, height: `${box.height}px` });
    c.width = Math.round(box.width * dpr);
    c.height = Math.round(box.height * dpr);
    const g = c.getContext("2d");
    g.lineCap = g.lineJoin = "round";
    g.lineWidth = Math.max(1.5 * dpr, c.height * BOARD_LINE);
    for (const { color, pts } of this.strokes.values()) {
      g.strokeStyle = color;
      g.beginPath();
      g.moveTo(pts[0] * c.width, pts[1] * c.height);
      // A single point still needs a line for the round caps to show.
      if (pts.length === 2) g.lineTo(pts[0] * c.width, pts[1] * c.height);
      for (let i = 2; i < pts.length; i += 2) g.lineTo(pts[i] * c.width, pts[i + 1] * c.height);
      g.stroke();
    }
  }
}

const remoteBoard = new Board($("remote"), $("remote-board"));
const previewBoard = new Board($("preview"), $("preview-board"));

/** Strokes go to the real screen only when a whole screen is shared. */
function boardOnScreen() {
  const surface = state.media?.getVideoTracks()[0]?.getSettings().displaySurface;
  return !!(state.media && state.opts.pointers && surface !== "window" && surface !== "browser");
}

/** The streamer turned the whiteboard on or off. */
function allowDrawing(on) {
  state.watching.canDraw = on;
  $("tool-draw").hidden = !on;
  if (!on) setDrawMode(false);
}

function addStroke(stream, from, stroke, pts) {
  if (stream === state.watching?.id && state.watching.canDraw !== false) remoteBoard.add(from, stroke, pts);
  if (stream === state.me && state.media && state.opts.board) {
    const isNew = !previewBoard.strokes.has(`${from}:${stroke}`);
    if (!previewBoard.add(from, stroke, pts)) return;
    if (boardOnScreen())
      // The helper picks the monitor as the board opens: the shape goes once per stroke.
      helperSend({ type: "draw", owner: from, stroke, pts, color: hexOf(nameOf(from)), ...(isNew ? shareShape() : {}) });
  }
}

/** Removes someone's strokes (null: everyone's) from a stream's board. */
function eraseStrokes(stream, from) {
  if (stream == null) return;
  if (stream === state.watching?.id) remoteBoard.erase(from);
  if (stream === state.me) {
    previewBoard.erase(from);
    helperSend(from === null ? { type: "clear" } : { type: "clear", owner: from });
  }
}

/** What is already drawn, for a viewer who just arrived. */
function sendBoard(id) {
  let strokes = [];
  let size = 0;
  const flush = () => {
    if (strokes.length) signal(id, { k: "board", strokes });
    strokes = [];
    size = 0;
  };
  for (const s of previewBoard.strokes.values()) {
    if (size + s.pts.length > STROKE_NUMBERS) flush(); // under the server's message limit
    strokes.push(s);
    size += s.pts.length + 20;
  }
  flush();
}

/** The helper (re)connected: put the whole board on the screen again. */
function redrawOnScreen() {
  if (!boardOnScreen()) return;
  for (const { from, stroke, pts } of previewBoard.strokes.values())
    for (let i = 0; i < pts.length; i += BATCH_NUMBERS)
      helperSend({ type: "draw", owner: from, stroke, pts: pts.slice(i, i + BATCH_NUMBERS), color: hexOf(nameOf(from)), ...(i ? {} : shareShape()) });
}

function drawCursor() {
  const c = hexOf(state.name);
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="30" height="30" viewBox="0 0 24 24" stroke-linecap="round" stroke-linejoin="round"><path d="${PEN_ICON}" fill="none" stroke="#000" stroke-opacity=".55" stroke-width="4.5"/><path d="${PEN_ICON}" fill="${c}" fill-opacity=".35" stroke="${c}" stroke-width="2"/></svg>`;
  return `url("data:image/svg+xml,${encodeURIComponent(svg)}") 5 25, crosshair`;
}

function setDrawMode(on) {
  state.drawMode = on;
  if (on) {
    setPointMode(false);
    $("stage-wrap").style.setProperty("--draw-cursor", drawCursor());
  } else endStroke();
  $("tool-draw").classList.toggle("on", on);
  $("stage-wrap").classList.toggle("drawing", on && state.ctl !== "active");
  remoteBoard.queue();
}

$("tool-draw").onclick = () => setDrawMode(!state.drawMode);
$("tool-clear").onclick = () => {
  if (!state.watching) return;
  endStroke();
  remoteBoard.erase(state.me);
  send({ t: "clear", stream: state.watching.id });
};
$("board-clear-all").onclick = () => send({ t: "clear", stream: state.me });

// The stroke being drawn: shown here at once, sent in batches.
let pen = null; // { pointer, stroke, last, out, timer }
let strokeSeq = 0;

function penFlush() {
  if (!pen?.out.length || !state.watching) return;
  send({ t: "draw", stream: state.watching.id, stroke: pen.stroke, pts: pen.out.splice(0, BATCH_NUMBERS) });
}

function penPoint(e) {
  const at = fraction($("remote"), e.clientX, e.clientY, true);
  if (!at) return;
  const p = [Math.round(at.x * 1e4) / 1e4, Math.round(at.y * 1e4) / 1e4];
  if (pen.last && Math.hypot(p[0] - pen.last[0], p[1] - pen.last[1]) < 0.0012) return;
  if (!remoteBoard.add(state.me, pen.stroke, p)) {
    if (remoteBoard.strokes.size >= BOARD_STROKES) {
      endStroke();
      notice("A lousa está cheia. Apague alguns desenhos para continuar.", { timeout: 4000 });
      return;
    }
    // This stroke is full: carry on in a new one from the same spot.
    while (pen.out.length) penFlush();
    pen.stroke = ++strokeSeq;
    const joined = [...pen.last, ...p];
    if (remoteBoard.add(state.me, pen.stroke, joined)) pen.out.push(...joined);
  } else pen.out.push(...p);
  pen.last = p;
}

function endStroke() {
  if (!pen) return;
  clearInterval(pen.timer);
  while (pen.out.length && state.watching) penFlush();
  pen = null;
}

$("remote").addEventListener("pointerdown", (e) => {
  if (!state.drawMode || !state.watching || state.ctl === "active" || e.button !== 0 || pen) return;
  if (!fraction($("remote"), e.clientX, e.clientY)) return;
  e.preventDefault();
  $("remote").setPointerCapture(e.pointerId);
  pen = { pointer: e.pointerId, stroke: ++strokeSeq, last: null, out: [], timer: setInterval(penFlush, 50) };
  penPoint(e);
});
$("remote").addEventListener("pointermove", (e) => {
  if (pen?.pointer !== e.pointerId) return;
  const list = e.getCoalescedEvents?.() ?? [];
  for (const p of list.length ? list : [e]) if (pen) penPoint(p);
});
for (const type of ["pointerup", "pointercancel"])
  $("remote").addEventListener(type, (e) => pen?.pointer === e.pointerId && endStroke());

/** Shape and thumbnail of what we share, for the helper to find the monitor. */
function shareShape() {
  const track = state.media?.getVideoTracks()[0];
  const s = track?.getSettings() ?? {};
  if (!state.paused) state.thumb = thumbOf($("preview"));
  return { aspect: s.width && s.height ? s.width / s.height : 0, thumb: state.thumb };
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
      announceChat();
      redrawOnScreen();
      if (state.paused) helperSend(pauseForHelper());
    } else if (m.type === "pauseKey") {
      if (state.media) setPaused(!state.paused);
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
      announceChat();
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
  const h = state.helperInfo;
  const el = $("helper-status");
  el.hidden = !h;
  $("helper-hint").hidden = !h;
  $("helper-missing").hidden = !!h;
  const windows = /Windows/.test(navigator.userAgent);
  $("helper-get").hidden = !windows;
  $("helper-windows-only").hidden = windows;
  if (h) {
    el.className = "small helper-ok";
    el.textContent = `ScreenShare ${h.version} conectado${h.overlay ? " · marcações · lousa" : ""}${h.chat ? " · chat na tela" : ""}${h.control ? " · controle remoto" : ""}.`;
  }
  setHelperOption("pointers", !!h?.overlay);
  setHelperOption("board", !!h?.overlay);
  setHelperOption("control", !!h?.control);
}

/** An option that does nothing without the local app: off and locked while it
 *  is missing, then back to what the person had chosen. */
function setHelperOption(o, available) {
  const box = $(`share-${o}`);
  if (box.disabled === !available) return;
  if (!available) box.dataset.wanted = box.checked ? "1" : "";
  box.checked = available && box.dataset.wanted === "1";
  box.disabled = !available;
  if (!state.media) return;
  state.opts[o] = box.checked;
  setLiveButton(o, box.checked);
  if (o === "board") applyLive.board(box.checked); // viewers get or lose the pencil
}

// ---------- pause ----------

// Paused, viewers get a black picture and silence, with "PAUSADO" over it:
// nothing of the screen goes out. The capture goes on, so it resumes at once.
const PAUSE_ICON = "M8 5v14M16 5v14";
const PLAY_ICON = "M7 4.5v15l12-7.5z";
/** The banner on the streamer's own monitor. */
const pauseForHelper = () => ({ type: "pause", on: true, label: state.helperInfo?.pauseKey ? "PAUSADO · aperte Pause para voltar" : "PAUSADO", ...shareShape() });

function setPaused(on) {
  if (on && !state.media) return;
  if (on === state.paused) return;
  if (on) shareShape(); // keeps the screen's picture, to find its monitor
  state.paused = on;
  if (state.media) {
    for (const t of state.media.getVideoTracks()) t.enabled = !on;
    for (const t of state.media.getAudioTracks()) t.enabled = !on && $("live-audio").classList.contains("on");
  }
  if (on) {
    endControl("paused");
    if (state.prompt) signal(state.prompt.id, { k: "ctlDeny", reason: "paused" });
    clearPrompt();
  }
  for (const id of state.viewers.keys()) signal(id, { k: "pause", on });
  helperSend(on ? pauseForHelper() : { type: "pause", on });
  const btn = $("pause-btn");
  btn.querySelector("path").setAttribute("d", on ? PLAY_ICON : PAUSE_ICON);
  btn.querySelector("span").textContent = on ? "Retomar" : "Pausar";
  btn.title = `${on ? "Retomar" : "Pausar"} a transmissão (tecla Pause)`;
  btn.classList.toggle("paused", on);
  btn.setAttribute("aria-pressed", on);
  $("preview-paused").hidden = !on;
  updateTitle();
}

$("pause-btn").onclick = () => setPaused(!state.paused);

// Without the local app, the key works while the page has the focus.
document.addEventListener("keydown", (e) => {
  if (e.code !== "Pause" || e.repeat || !state.media || state.helperInfo?.pauseKey) return;
  e.preventDefault();
  setPaused(!state.paused);
});

/** For viewers: what the streamer paused. */
function showPaused(on) {
  const w = state.watching;
  $("remote-paused").hidden = !on;
  $("remote-paused-who").textContent = on && w ? `${nameOf(w.id)} pausou a transmissão.` : "";
  if (w) w.paused = on;
  if (on) {
    setPointMode(false);
    setDrawMode(false);
    if (state.ctl === "requesting") {
      signal(w.id, { k: "ctlStop" });
      setCtl("off");
    }
  }
  for (const id of ["tool-point", "tool-draw", "tool-control"]) $(id).disabled = on;
}

// ---------- remote control: streamer side ----------

function clearPrompt() {
  state.prompt?.el.remove();
  state.prompt = null;
}

function onControlRequest(from) {
  if (state.paused) {
    signal(from, { k: "ctlDeny", reason: "paused" });
    return;
  }
  const surface = state.media?.getVideoTracks()[0]?.getSettings().displaySurface;
  if (!state.viewers.has(from) || !state.opts.control || !state.helperInfo?.control || surface !== "monitor") {
    signal(from, { k: "ctlDeny", reason: "unavailable" });
    return;
  }
  if (state.controller != null || state.prompt) {
    signal(from, { k: "ctlDeny", reason: "busy" });
    return;
  }
  const el = notice(`${nameOf(from)} pede para controlar seu mouse e teclado na tela compartilhada.`, {
    icon: MOUSE_ICON,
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
  if (!ok || !state.viewers.has(id) || !state.opts.control) {
    if (ok) helperSend({ type: "control", on: false });
    signal(id, { k: "ctlDeny", reason: "unavailable" });
    if (!ok) notice("Não foi possível iniciar o controle remoto: o ScreenShare da bandeja não respondeu.", { timeout: 7000 });
    return;
  }
  state.controller = id;
  signal(id, { k: "ctlGranted" });
  state.controlNotice = notice(`${nameOf(id)} está controlando seu mouse e teclado. Aperte Esc no seu teclado para parar a qualquer momento.`, {
    icon: MOUSE_ICON,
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
  $("stage-wrap").classList.toggle("drawing", state.drawMode && s !== "active");
  if (s === "active") endStroke();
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

// ---------- shared folder: the streamer's side ----------

// The streamer picks a folder and viewers browse it, read-only, over the peer
// connection that already carries the video. On the "files" channel:
//   viewer -> streamer  {t:"open",path} (and follow its changes) | {t:"close"}
//   streamer -> viewer  {t:"folder",name} | {t:"list",path,entries,last,cut,err}
// `path` is the list of names from the folder down. On a "get" channel:
//   viewer -> streamer  {path}, then {ack} with the bytes it has stored
//   streamer -> viewer  {size}, the bytes, then {end:true}; or {err}
const DIR_MAX = 5000;
const CHUNK = 64 * 1024; // what every browser takes in one message
const WINDOW = 4 * 1024 * 1024; // sent and not stored yet

/** Left out of the list, and refused if asked for by name. */
const isHidden = (name) => /^\.|^~\$|^(desktop\.ini|thumbs\.db)$/i.test(name);

const keyOf = (path) => path.join("/"); // names can't have a "/"
const validPath = (p) => Array.isArray(p) && p.length <= 64 && p.every((n) => typeof n === "string" && n && !isHidden(n));

async function dirAt(path) {
  let dir = state.folder;
  if (!dir) throw new DOMException("", "NotFoundError");
  for (const name of path) dir = await dir.getDirectoryHandle(name);
  return dir;
}

async function fileAt(path) {
  const dir = await dirAt(path.slice(0, -1));
  return (await dir.getFileHandle(path.at(-1))).getFile();
}

/** A folder's content as [name, size, modified], size -1 for folders. */
async function scanDir(path) {
  const found = [];
  let cut = false;
  for await (const h of (await dirAt(path)).values()) {
    if (isHidden(h.name)) continue;
    if (found.length >= DIR_MAX) {
      cut = true;
      break;
    }
    found.push(h);
  }
  const entries = [];
  for (let i = 0; i < found.length; i += 64) {
    const part = await Promise.all(found.slice(i, i + 64).map(async (h) => {
      if (h.kind === "directory") return [h.name, -1, 0];
      const f = await h.getFile().catch(() => null); // gone or locked meanwhile
      return f && [h.name, f.size, f.lastModified];
    }));
    entries.push(...part.filter(Boolean));
  }
  return { entries, cut };
}

const dirs = new Map(); // path key -> { subs, last, json }: folders someone has open

/** Calls `fn` with the folder's content now and whenever it changes. */
function followDir(path, fn) {
  const key = keyOf(path);
  let d = dirs.get(key);
  if (!d) {
    d = { subs: new Set(), last: null, json: "" };
    dirs.set(key, d);
    void (async () => {
      while (dirs.get(key) === d) {
        const t = performance.now();
        const now = await scanDir(path).catch((e) => ({ entries: [], err: e?.name === "NotFoundError" ? "gone" : "read" }));
        if (dirs.get(key) !== d) return;
        const json = JSON.stringify(now);
        if (json !== d.json) {
          d.json = json;
          d.last = now;
          for (const f of d.subs) f(now);
        }
        // Huge folders are looked at less often.
        await new Promise((r) => setTimeout(r, Math.max(2000, (performance.now() - t) * 5)));
      }
    })();
  } else if (d.last) fn(d.last);
  d.subs.add(fn);
  return () => {
    d.subs.delete(fn);
    if (!d.subs.size && dirs.get(key) === d) dirs.delete(key);
  };
}

function filesSend(ch, msg) {
  if (ch?.readyState === "open") ch.send(JSON.stringify(msg));
}
const tellFolder = (v) => filesSend(v.files, { t: "folder", name: state.folder?.name ?? null });

/** Starts sharing a folder, changes it, or (null) stops. */
function shareFolder(handle) {
  if (!handle && !state.folder) return;
  state.folder = handle;
  dirs.clear();
  for (const v of state.viewers.values()) {
    stopServing(v);
    tellFolder(v);
  }
  const btn = $("live-folder");
  btn.classList.toggle("on", !!handle);
  btn.title = handle ? `Pasta compartilhada: ${handle.name}` : "Compartilhar uma pasta";
}

function stopServing(v) {
  v.unsub?.();
  v.unsub = null;
  for (const t of [...v.transfers]) t.stop();
}

function parseMessage(data) {
  try {
    return JSON.parse(data) ?? {};
  } catch {
    return {};
  }
}

function onFilesRequest(v, data) {
  const m = parseMessage(data);
  if (m.t !== "open" && m.t !== "close") return;
  v.unsub?.();
  v.unsub = null;
  if (m.t === "close" || !state.folder || !validPath(m.path)) return;
  v.unsub = followDir(m.path, ({ entries, cut, err }) => {
    // In parts: a message has a size limit.
    for (let i = 0; i === 0 || i < entries.length; i += 100) {
      filesSend(v.files, { t: "list", path: m.path, entries: entries.slice(i, i + 100), last: i + 100 >= entries.length, cut, err });
    }
  });
}

// The streamer's tab is usually hidden, where timers fire once a second: too
// coarse to pace an upload. A worker's are not slowed down.
let clock = null;
let clockId = 0;
const clockWaits = new Map();
function sleepExact(ms) {
  if (!clock) {
    const code = "onmessage = (e) => setTimeout(() => postMessage(e.data[0]), e.data[1])";
    clock = new Worker(URL.createObjectURL(new Blob([code], { type: "text/javascript" })));
    clock.onmessage = (e) => {
      clockWaits.get(e.data)?.();
      clockWaits.delete(e.data);
    };
  }
  return new Promise((r) => {
    clockWaits.set(++clockId, r);
    clock.postMessage([clockId, ms]);
  });
}

const RATE_MIN = 256 * 1024; // bytes/s, to each viewer
const RATE_MAX = 64 * 1024 * 1024;

/** Once a second while a viewer downloads: speeds up until the video to them
 *  starts to suffer (its bandwidth estimate falls, or the delay grows). */
async function tunePace(v) {
  const p = v.pace;
  let room = 0, rtt = 0;
  for (const s of (await v.pc.getStats().catch(() => new Map())).values()) {
    if (s.type !== "candidate-pair" || !s.nominated || s.state !== "succeeded") continue;
    room = s.availableOutgoingBitrate ?? 0;
    rtt = s.currentRoundTripTime ?? 0;
  }
  const used = p.used;
  p.used = 0;
  p.room = Math.max(room, p.room * 0.98);
  if (rtt) p.rtt = Math.min(rtt, p.rtt);
  const squeezed = room && room < Math.min(state.quality.kbps * 1000, p.room * 0.7);
  if (squeezed || rtt > p.rtt + 0.15) p.rate = Math.max(RATE_MIN, p.rate * 0.6);
  else if (used > p.rate * 0.7) p.rate = Math.min(RATE_MAX, p.rate * 1.3);
}

/** Answers one download. */
function serveFile(v, ch) {
  if (ch.label !== "get" || v.transfers.size >= 8) {
    ch.close();
    return;
  }
  let asked = false, stopped = false, sent = 0, acked = 0, wake = () => {};
  const t = {
    stop() {
      if (stopped) return;
      stopped = true;
      v.transfers.delete(t);
      if (!v.transfers.size) {
        clearInterval(v.pace.timer);
        v.pace = null;
      }
      ch.close();
      wake();
    },
  };
  v.transfers.add(t);
  if (!v.pace) {
    v.pace = { rate: 2 * 1024 * 1024, next: 0, used: 0, room: 0, rtt: Infinity };
    v.pace.timer = setInterval(() => void tunePace(v), 1000);
  }
  ch.bufferedAmountLowThreshold = 2 * CHUNK;
  ch.onbufferedamountlow = () => wake();
  ch.onclose = t.stop;
  ch.onmessage = (e) => {
    const m = parseMessage(e.data);
    if (Number.isFinite(m.ack)) {
      acked = m.ack;
      wake();
    } else if (!asked) {
      asked = true;
      run(m.path).catch((err) => stopped || filesSend(ch, { err: err?.name === "NotFoundError" ? "gone" : "read" }));
    }
  };
  async function run(path) {
    if (!validPath(path) || !path.length) throw new DOMException("", "NotFoundError");
    const file = await fileAt(path);
    if (stopped) return;
    filesSend(ch, { size: file.size });
    for (let at = 0; at < file.size; at += 16 * CHUNK) {
      // Fails if the file changed since: half of each version is no use.
      const block = await file.slice(at, at + 16 * CHUNK).arrayBuffer();
      for (let i = 0; i < block.byteLength; i += CHUNK) {
        const part = new Uint8Array(block, i, Math.min(CHUNK, block.byteLength - i));
        while (!stopped && (sent - acked > WINDOW || ch.bufferedAmount > 8 * CHUNK)) await new Promise((r) => (wake = r));
        if (stopped) return;
        const p = v.pace, now = performance.now();
        p.next = Math.max(now, p.next) + (part.length / p.rate) * 1000;
        p.used += part.length;
        if (p.next - now > 15) await sleepExact(p.next - now);
        if (stopped || ch.readyState !== "open") return;
        ch.send(part);
        sent += part.length;
      }
    }
    filesSend(ch, { end: true });
  }
}

// ---------- shared folder: the window ----------

const FOLDER_ICON = "M3 6h6l2 2.5h10V19H3z";
const FILE_ICON = "M6 3h8l4 4v14H6zM14 3v4h4";
const IMAGE_ICON = "M4 5h16v14H4zM4 16l4.5-4.5 4 4L15 13l5 4.5M15.5 8.5v.01";
const DOWNLOAD_ICON = "M12 4v11M7 10.5l5 5 5-5M4 20h16";
const DONE_ICON = "M5 12.5l4.5 4.5L19 7.5";

const IMAGE_TYPES = { png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp", avif: "image/avif", bmp: "image/bmp" };
const PREVIEW_MAX = 25 * 1024 * 1024;
const MEMORY_SMALL = 100 * 1024 * 1024; // up to here, a plain browser download
const MEMORY_MAX = 500 * 1024 * 1024; // where the page can't write to disk
const GETS_AT_ONCE = 3;

const files = {
  host: false, // showing our own folder
  path: [],
  entries: null, // null: loading
  parts: [],
  cut: false,
  err: "",
  note: "",
  rows: new Map(),
  unsub: null,
  gets: new Map(), // path key -> download, see getFile()
  preview: null,
};

const imageType = (name) => IMAGE_TYPES[name.split(".").at(-1).toLowerCase()];

function sizeText(n) {
  if (n < 1024) return `${n} B`;
  let u = -1;
  do {
    n /= 1024;
    u++;
  } while (n >= 1000 && u < 3);
  return `${n.toLocaleString("pt-BR", { maximumFractionDigits: n < 10 ? 1 : 0 })} ${["KB", "MB", "GB", "TB"][u]}`;
}

function dateText(ms) {
  const d = new Date(ms), day = new Date();
  if (d.toDateString() === day.toDateString()) return `hoje ${d.toLocaleTimeString("pt-BR", { hour: "2-digit", minute: "2-digit" })}`;
  day.setDate(day.getDate() - 1);
  return d.toDateString() === day.toDateString() ? "ontem" : d.toLocaleDateString("pt-BR");
}

/** A problem, where it can be seen: the open window covers the notices. */
let noteTimer = 0;
function filesNote(text) {
  if (!$("files-dialog").open) {
    notice(text, { timeout: 9000 });
    return;
  }
  files.note = text;
  clearTimeout(noteTimer);
  noteTimer = setTimeout(() => {
    files.note = "";
    renderGets();
  }, 9000);
  renderGets();
}

function openFiles(host) {
  files.host = host;
  files.note = "";
  if (!$("files-dialog").open) $("files-dialog").showModal();
  openDir([]);
}

function openDir(path) {
  files.path = path;
  files.entries = null;
  files.parts = [];
  files.err = "";
  files.cut = false;
  files.rows.clear();
  files.unsub?.();
  files.unsub = null;
  renderPath();
  renderFiles();
  $("files-list").scrollTop = 0;
  if (!files.host) filesSend(state.watching?.files, { t: "open", path });
  else if (state.folder) files.unsub = followDir(path, showDir);
}

const byName = new Intl.Collator("pt-BR", { numeric: true, sensitivity: "base" });
function showDir({ entries, cut, err }) {
  files.entries = [...entries].sort((a, b) => (b[1] < 0) - (a[1] < 0) || byName.compare(a[0], b[0]));
  files.cut = !!cut;
  files.err = err ?? "";
  renderFiles();
}

const openFolderName = () => (files.host ? state.folder?.name : state.watching?.folder);

function renderPath() {
  const all = [openFolderName() ?? "", ...files.path];
  $("files-path").replaceChildren(...all.flatMap((name, i) => {
    const b = document.createElement("button");
    b.type = "button";
    b.textContent = b.title = name;
    if (i === all.length - 1) b.setAttribute("aria-current", "page");
    else b.onclick = () => openDir(files.path.slice(0, i));
    return i ? ["›", b] : [b];
  }));
}

function renderFiles() {
  const shared = !!openFolderName();
  const list = $("files-list");
  $("files-dialog").classList.toggle("listing", shared);
  $("files-title").textContent = !files.host ? `Arquivos de ${nameOf(state.watching?.id)}` : shared ? "Sua pasta compartilhada" : "Compartilhar uma pasta";
  $("files-intro").hidden = shared;
  $("files-host").hidden = !files.host;
  $("files-stop").hidden = !shared;
  $("files-pick").querySelector("span").textContent = shared ? "Trocar pasta" : "Escolher pasta";
  $("files-pick").disabled = !window.showDirectoryPicker;
  $("files-unsupported").hidden = !!window.showDirectoryPicker;
  $("files-path").hidden = !shared;
  const entries = files.entries ?? [];
  const empty = !shared || entries.length ? ""
    : files.err === "gone" ? "Esta pasta não existe mais."
    : files.err ? "Não deu para ler esta pasta."
    : files.entries ? "Pasta vazia." : "Carregando…";
  $("files-empty").textContent = empty;
  $("files-empty").hidden = !empty;
  list.hidden = !entries.length;
  // Rows that didn't change are kept, with the scroll and the focus.
  const top = list.scrollTop, focused = document.activeElement;
  const rows = new Map();
  for (const e of entries) {
    const id = JSON.stringify(e);
    rows.set(id, files.rows.get(id) ?? fileRow(e));
  }
  files.rows = rows;
  const next = [...rows.values()];
  if (next.length !== list.childElementCount || next.some((li, i) => li !== list.children[i])) {
    list.replaceChildren(...next);
    list.scrollTop = top;
    if (list.contains(focused)) focused.focus({ preventScroll: true });
  }
  renderGets();
}

function fileRow([name, size, at]) {
  const li = document.createElement("li");
  const path = [...files.path, name];
  const isDir = size < 0, image = imageType(name) && size <= PREVIEW_MAX;
  const open = isDir ? () => openDir(path) : image ? () => previewFile(path) : files.host ? null : () => getFile(path, size, at);
  const main = document.createElement(open ? "button" : "div");
  main.className = "file-name";
  main.title = name;
  if (open) {
    main.type = "button";
    main.onclick = open;
  }
  const label = document.createElement("span");
  label.textContent = name;
  main.append(iconOf(isDir ? FOLDER_ICON : imageType(name) ? IMAGE_ICON : FILE_ICON), label);
  li.append(main);
  if (isDir) {
    li.className = "dir";
    return li;
  }
  const about = [["size", sizeText(size)], ["date", dateText(at)]].map(([cls, text]) => {
    const s = document.createElement("span");
    s.className = `meta ${cls}`;
    s.textContent = text;
    return s;
  });
  li.append(...about);
  if (files.host) return li;

  const act = document.createElement("button");
  act.type = "button";
  act.className = "act";
  const getting = document.createElement("span");
  getting.className = "getting";
  getting.hidden = true;
  const bar = document.createElement("progress");
  bar.max = size || 1;
  bar.setAttribute("aria-label", `Baixando ${name}`);
  const pct = document.createElement("span");
  getting.append(bar, pct);
  li.append(getting, act);
  let shown = "";
  li.update = () => {
    const found = files.gets.get(keyOf(path));
    const g = found?.at === at && found.size === size ? found : null; // not of an older version
    const busy = g && g.state !== "done";
    const look = busy ? "busy" : g ? "done" : "idle";
    if (look !== shown) {
      shown = look;
      for (const s of about) s.hidden = !!busy;
      getting.hidden = !busy;
      li.classList.toggle("done", look === "done");
      act.replaceChildren(iconOf(busy ? CLOSE_ICON : g ? DONE_ICON : DOWNLOAD_ICON));
      act.title = busy ? "Cancelar" : g ? "Baixado. Clique para baixar de novo" : "Baixar";
      act.setAttribute("aria-label", `${busy ? "Cancelar" : g ? "Baixar de novo" : "Baixar"} ${name}`);
    }
    if (!busy) return;
    bar.value = g.got;
    pct.textContent = g.state === "waiting" ? "Na fila" : `${Math.floor((g.got / (size || 1)) * 100)}%`;
  };
  act.onclick = () => {
    const g = files.gets.get(keyOf(path));
    if (g && g.state !== "done") g.cancel();
    else void getFile(path, size, at);
  };
  return li;
}

/** Progress: on each row, under the list and on the toolbar's button. */
function renderGets() {
  for (const li of files.rows.values()) li.update?.();
  const busy = [...files.gets.values()].filter((g) => g.state !== "done");
  const total = busy.reduce((n, g) => n + g.size, 0), got = busy.reduce((n, g) => n + g.got, 0);
  const pct = Math.floor((got / (total || 1)) * 100);
  const text = files.note || [
    busy.length && !files.host ? `${busy.length === 1 ? "Baixando 1 arquivo" : `Baixando ${busy.length} arquivos`} · ${pct}% de ${sizeText(total)}` : "",
    files.cut ? `Mostrando só ${DIR_MAX.toLocaleString("pt-BR")} itens desta pasta.` : "",
  ].filter(Boolean).join(" · ");
  $("files-status").textContent = text;
  $("files-status").hidden = !text;
  $("files-status").classList.toggle("warn", !!files.note);
  const btn = $("tool-files");
  btn.classList.toggle("getting", busy.length > 0);
  btn.style.setProperty("--done", `${pct}%`);
  btn.title = busy.length ? `Arquivos: baixando, ${pct}%` : "Arquivos";
}

$("files-dialog").addEventListener("close", () => {
  files.unsub?.();
  files.unsub = null;
  files.preview?.cancel();
  if (!files.host) filesSend(state.watching?.files, { t: "close" });
});
$("files-close").onclick = () => $("files-dialog").close();
$("files-dialog").addEventListener("click", (e) => {
  if (e.target !== $("files-dialog")) return;
  const r = $("files-dialog").getBoundingClientRect(); // the padding is the dialog too
  if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) $("files-dialog").close();
});
$("live-folder").onclick = () => state.media && openFiles(true);
$("tool-files").onclick = () => state.watching?.folder && openFiles(false);
$("files-stop").onclick = () => {
  shareFolder(null);
  openDir([]);
};
$("files-pick").onclick = async () => {
  let handle;
  try {
    handle = await showDirectoryPicker({ id: "ss-folder", mode: "read" });
  } catch (err) {
    if (err?.name !== "AbortError") filesNote("Não foi possível abrir essa pasta.");
    return;
  }
  if (!state.media) return; // the stream ended meanwhile
  shareFolder(handle);
  if ($("files-dialog").open) openDir([]);
};

// ---------- shared folder: the viewer's side ----------

function onFilesMessage(w, data) {
  if (state.watching !== w) return;
  const m = parseMessage(data);
  if (m.t === "folder") onFolder(w, typeof m.name === "string" ? m.name : null);
  if (m.t !== "list" || files.host || !$("files-dialog").open) return;
  if (!Array.isArray(m.path) || keyOf(m.path) !== keyOf(files.path) || !Array.isArray(m.entries)) return;
  files.parts.push(...m.entries.filter((e) => Array.isArray(e) && typeof e[0] === "string" && Number.isFinite(e[1]) && Number.isFinite(e[2])));
  if (m.last) showDir({ entries: files.parts.splice(0), cut: m.cut, err: m.err });
}

/** The folder of who we watch: a new one, another, or none. */
function onFolder(w, name) {
  if (!name && !w.folder) return;
  const open = $("files-dialog").open && !files.host;
  const lost = [...files.gets.values()].filter((g) => g.state !== "done");
  w.folder = name;
  files.preview?.cancel();
  files.gets.clear(); // first: cancelling one starts the next in line
  for (const g of lost) g.cancel();
  $("tool-files").hidden = !name;
  renderGets();
  if (name && open) openDir([]);
  else if (open) $("files-dialog").close();
  if (lost.length) notice(lost.length === 1 ? `O download de ${lost[0].name} foi interrompido.` : `${lost.length} downloads foram interrompidos.`, { red: true });
  if (name && !open) {
    notice(`${nameOf(w.id)} compartilhou a pasta ${name}.`, {
      icon: FOLDER_ICON,
      timeout: 10000,
      actions: [{ label: "Ver arquivos", strong: true, onClick: (el) => {
        el.remove();
        if (state.watching === w && w.folder) openFiles(false);
      } }],
    });
  } else if (open && !name) notice("A pasta não está mais sendo compartilhada.", { timeout: 5000 });
}

/** Receives a file, handing each piece to `write`. Rejects with the reason:
 *  gone, read (changed or unreadable), write, lost or cancelled. */
function receive(path, write) {
  const ch = state.watching.pc.createDataChannel("get", { ordered: true });
  ch.binaryType = "arraybuffer";
  let size = -1, stored = 0, told = 0, over = false, queue = Promise.resolve(), fail;
  const done = new Promise((resolve, reject) => {
    fail = (why) => reject(new Error(why));
    ch.onopen = () => ch.send(JSON.stringify({ path }));
    ch.onclose = () => fail("lost");
    ch.onmessage = (e) => {
      if (typeof e.data !== "string") {
        queue = queue.then(() => over || write(e.data)).then(() => {
          stored += e.data.byteLength;
          if (stored - told < 4 * CHUNK) return;
          told = stored;
          filesSend(ch, { ack: stored });
        }).catch(() => fail("write"));
        return;
      }
      const m = parseMessage(e.data);
      if (m.err) fail(m.err);
      else if (m.end) queue.then(() => (stored === size ? resolve() : fail("read")));
      else if (Number.isFinite(m.size)) size = m.size;
    };
  }).finally(() => {
    over = true;
    ch.onclose = ch.onmessage = null;
    ch.close();
  });
  return { done, cancel: () => fail("cancelled") };
}

/** Somewhere to put a download: the disk when large and the browser lets us. */
async function saveTarget(name, size) {
  if (size > MEMORY_SMALL && window.showSaveFilePicker) {
    const handle = await showSaveFilePicker({ suggestedName: name }).catch((e) => {
      if (e instanceof TypeError) return showSaveFilePicker(); // a name it refuses
      throw e;
    });
    const out = await handle.createWritable();
    return {
      write: (b) => out.write(b),
      finish: () => out.close(),
      async drop() {
        await out.abort().catch(() => {});
        // The picker leaves an empty file; one that was there keeps its content.
        if ((await handle.getFile()).size === 0) await handle.remove?.();
      },
    };
  }
  if (size > MEMORY_MAX) {
    filesNote(`${name} tem ${sizeText(size)}. Para baixar arquivos com mais de 500 MB, use o Chrome ou Edge no computador.`);
    return null;
  }
  let parts = [], few = [], n = 0;
  return {
    async write(b) {
      few.push(b);
      n += b.byteLength;
      if (n < 8 * 1024 * 1024) return;
      parts.push(new Blob(few)); // the browser may keep these out of memory
      few = [];
      n = 0;
    },
    async finish() {
      const a = document.createElement("a");
      a.href = URL.createObjectURL(new Blob([...parts, ...few], { type: "application/octet-stream" }));
      a.download = name;
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 60000);
    },
    async drop() {
      parts = [];
      few = [];
    },
  };
}

const GET_ERRORS = {
  gone: (n) => `${n} não existe mais na pasta.`,
  read: (n) => `Não deu para ler ${n}. Se o arquivo foi alterado agora, tente de novo.`,
  write: (n) => `Não deu para salvar ${n}. Veja se há espaço no disco.`,
  lost: (n) => `O download de ${n} foi interrompido.`,
};

async function getFile(path, size, at) {
  const key = keyOf(path), name = path.at(-1), w = state.watching;
  const pending = () => files.gets.has(key) && files.gets.get(key).state !== "done";
  if (pending()) return;
  let target;
  try {
    target = await saveTarget(name, size);
  } catch (err) {
    if (err?.name !== "AbortError") filesNote(GET_ERRORS.write(name));
    return;
  }
  if (!target) return;
  const drop = () => target.drop().catch(() => {});
  const folder = w?.folder;
  if (state.watching !== w || !folder || pending()) { // changed behind the picker
    await drop();
    return;
  }
  const g = { name, size, at, got: 0, state: "waiting", stop: drop };
  let cancelled = false;
  g.cancel = () => {
    cancelled = true;
    if (files.gets.get(key) === g) files.gets.delete(key);
    g.stop();
    nextGets();
    renderGets();
  };
  g.run = async () => {
    g.state = "active";
    try {
      const r = receive(path, async (b) => {
        await target.write(b);
        g.got += b.byteLength;
        drawGets();
      });
      g.stop = r.cancel;
      await r.done;
      await target.finish().catch(() => {
        throw new Error("write");
      });
      g.state = "done";
    } catch (err) {
      await drop();
      if (files.gets.get(key) === g) files.gets.delete(key);
      if (!cancelled) filesNote((GET_ERRORS[err?.message] ?? GET_ERRORS.lost)(name));
    }
    nextGets();
    renderGets();
  };
  files.gets.set(key, g);
  nextGets();
  renderGets();
}

function nextGets() {
  const all = [...files.gets.values()];
  let free = GETS_AT_ONCE - all.filter((g) => g.state === "active").length;
  for (const g of all) if (g.state === "waiting" && free-- > 0) void g.run();
}

let getsDrawn = 0;
function drawGets() {
  if (performance.now() - getsDrawn < 150) return;
  getsDrawn = performance.now();
  renderGets();
}

/** An image of the folder, in the same window as those of the chat. */
async function previewFile(path) {
  const name = path.at(-1), dialog = $("files-dialog");
  files.preview?.cancel();
  let mine = null, url = "";
  dialog.style.cursor = "progress";
  try {
    let blob;
    if (files.host) blob = await fileAt(path);
    else {
      const parts = [];
      let n = 0;
      mine = files.preview = receive(path, async (b) => {
        if ((n += b.byteLength) > 2 * PREVIEW_MAX) throw new Error("too large");
        parts.push(b);
      });
      await mine.done;
      blob = new Blob(parts, { type: imageType(name) });
    }
    url = URL.createObjectURL(blob);
    const test = new Image();
    test.src = url;
    await test.decode();
    if (dialog.open && !$("lightbox").open) {
      $("lightbox-img").src = url;
      $("lightbox-img").alt = name;
      $("lightbox").showModal();
      url = ""; // freed when it closes
    }
  } catch (err) {
    if (err?.message !== "cancelled") filesNote(`Não deu para abrir ${name}.`);
  } finally {
    if (url) URL.revokeObjectURL(url);
    if (files.preview === mine) {
      files.preview = null;
      dialog.style.cursor = "";
    }
  }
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
