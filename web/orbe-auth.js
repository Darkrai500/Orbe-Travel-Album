/* orbe-auth.js — authentication gate + account/Drive UI for Orbe.
 *
 * Sits in front of the app: the globe renders behind, blurred and dimmed, while
 * a glass card asks for the password (or, on a brand-new account, to create
 * one). On success the card dissolves and the camera descends into the globe —
 * the same cinematic intro the app already has, reused as the login transition.
 *
 * window.OrbeAuth.gate(onAuthed)  — call once at boot; onAuthed({descend}) runs
 * after a valid session exists. The module also owns the account menu (logout)
 * and the per-user Google Drive connection panel.
 */
(function () {
  'use strict';
  const D = window.OrbeData;
  const elx = (tag, cls, html) => { const e = document.createElement(tag); if (cls) e.className = cls; if (html != null) e.innerHTML = html; return e; };
  const initials = (name) => (name || '?').trim().split(/\s+/).slice(0, 2).map((w) => w[0]).join('').toUpperCase();

  let onAuthedCb = null;
  let currentUser = null;

  // ── styles (self-contained so the module is drop-in) ───────────────────────
  injectCSS(`
  html.orbe-auth, html.orbe-auth body { overflow:hidden; height:100%; }
  #globe { transition: filter 1.1s ease, transform 1.4s ease; }
  html.orbe-auth #globe { filter: blur(3px) brightness(.74) saturate(1.05); transform: scale(1.06); }
  html.orbe-auth #orbe-loading { display:none; }

  #orbe-auth { position:fixed; inset:0; z-index:50; display:flex; align-items:center; justify-content:center; padding:24px;
    background: radial-gradient(125% 120% at 50% 26%, rgba(6,9,17,.28) 0%, rgba(3,4,9,.72) 68%, rgba(2,3,7,.88) 100%);
    opacity:0; animation: oa-in .7s ease forwards; }
  #orbe-auth.oa-leaving { animation: oa-out .85s ease forwards; pointer-events:none; }
  @keyframes oa-in { to { opacity:1 } } @keyframes oa-out { to { opacity:0 } }

  .oa-card { position:relative; width:min(400px,100%); padding:38px 34px 30px;
    background: var(--panel); border:.5px solid var(--hair); border-radius:22px;
    -webkit-backdrop-filter: blur(26px) saturate(150%); backdrop-filter: blur(26px) saturate(150%);
    box-shadow: 0 40px 120px rgba(0,0,0,.6), 0 0 0 .5px rgba(255,255,255,.05) inset, 0 0 90px -36px var(--glow);
    transform: translateY(18px) scale(.985); opacity:0; animation: oa-card .9s cubic-bezier(.16,.84,.3,1) .1s forwards; }
  @keyframes oa-card { to { transform:none; opacity:1 } }
  .oa-card.oa-out { animation: oa-cardout .7s ease forwards; }
  @keyframes oa-cardout { to { transform: translateY(-10px) scale(1.035); opacity:0 } }

  .oa-brand { text-align:center; font-family:var(--serif); font-weight:300; font-size:46px; letter-spacing:.05em; line-height:1;
    text-shadow: 0 0 42px color-mix(in srgb, var(--accent) 30%, transparent); }
  .oa-tag { text-align:center; margin-top:9px; font-size:12.5px; letter-spacing:.07em; color:var(--muted); }
  .oa-tag b { color:var(--text); font-weight:500 }
  .oa-tag .amp { color:var(--accent); font-family:var(--serif); font-style:italic; font-size:1.2em; padding:0 1px }

  .oa-profile { display:flex; align-items:center; gap:13px; justify-content:center; margin:26px 0 4px }
  .oa-avatar { flex:0 0 auto; width:46px; height:46px; border-radius:50%; display:grid; place-items:center;
    font-family:var(--serif); font-weight:500; font-size:18px; color:#1a1206;
    background: linear-gradient(140deg, var(--accent), #ffd9a0); box-shadow: 0 8px 24px -8px var(--glow); }
  .oa-who-name { font-size:15.5px; font-weight:500; letter-spacing:.01em }
  .oa-who-sub { font-size:11px; color:var(--faint); letter-spacing:.16em; text-transform:uppercase; margin-top:2px }

  .oa-pickers { display:flex; gap:22px; justify-content:center; flex-wrap:wrap; margin:26px 0 4px }
  .oa-pick { background:none; border:0; cursor:pointer; display:flex; flex-direction:column; align-items:center; gap:9px;
    color:var(--muted); transition:color .2s, transform .15s }
  .oa-pick:hover { color:var(--text); transform:translateY(-2px) }
  .oa-pick .oa-avatar { width:62px; height:62px; font-size:24px }
  .oa-pick span { font-size:13px }

  .oa-form { margin-top:18px }
  .oa-input { width:100%; margin-top:11px; background: rgba(255,255,255,.04); border:.5px solid var(--hair); border-radius:12px;
    padding:13px 15px; color:var(--text); font-family:var(--sans); font-size:14.5px; letter-spacing:.02em; outline:none;
    transition: border-color .2s, box-shadow .2s, background .2s; }
  .oa-input::placeholder { color: var(--faint) }
  .oa-input:focus { border-color: color-mix(in srgb, var(--accent) 55%, transparent); background: rgba(255,255,255,.06);
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 13%, transparent); }

  .oa-btn { width:100%; margin-top:18px; padding:13px; border:0; border-radius:12px; cursor:pointer;
    background: var(--accent); color:#1a1206; font-family:var(--sans); font-weight:600; font-size:14px; letter-spacing:.02em;
    display:flex; align-items:center; justify-content:center; gap:9px; transition: filter .2s, transform .05s; }
  .oa-btn:hover { filter: brightness(1.07) } .oa-btn:active { transform: translateY(1px) }
  .oa-btn[disabled] { opacity:.55; cursor:default }
  .oa-btn .oa-spin { width:15px; height:15px; border-radius:50%; border:2px solid rgba(26,18,6,.3); border-top-color:#1a1206; animation: spin .8s linear infinite; }

  .oa-error { margin-top:13px; min-height:15px; text-align:center; font-size:12.5px; color:#ff9c8c; letter-spacing:.01em; opacity:0; transition:opacity .2s }
  .oa-error.show { opacity:1 }
  .oa-hint { margin-top:12px; text-align:center; font-size:11.5px; color:var(--faint); line-height:1.5 }
  .oa-back { background:none; border:0; color:var(--faint); font-size:12px; cursor:pointer; margin-top:14px; width:100%; letter-spacing:.04em; transition:color .2s }
  .oa-back:hover { color:var(--text) }

  /* account menu (top-right) */
  #oa-account { position:relative; }
  .oa-acc-btn { width:34px; height:34px; border-radius:50%; border:.5px solid var(--hair); cursor:pointer; padding:0;
    font-family:var(--serif); font-weight:500; font-size:13px; color:#1a1206;
    background: linear-gradient(140deg, var(--accent), #ffd9a0); box-shadow:0 4px 14px -5px var(--glow); transition: transform .15s }
  .oa-acc-btn:hover { transform: scale(1.06) }
  .oa-menu { position:absolute; top:44px; right:0; min-width:208px; background: var(--panel-solid); border:.5px solid var(--hair);
    border-radius:14px; padding:7px; -webkit-backdrop-filter: blur(18px); backdrop-filter: blur(18px);
    box-shadow: 0 20px 60px rgba(0,0,0,.55); display:none; flex-direction:column; gap:2px; }
  .oa-menu.show { display:flex }
  .oa-menu-head { padding:9px 11px 8px; border-bottom:.5px solid var(--hair); margin-bottom:5px }
  .oa-menu-name { font-size:13.5px; font-weight:500 } .oa-menu-sub { font-size:11px; color:var(--faint); margin-top:2px }
  .oa-menu-item { display:flex; align-items:center; gap:10px; width:100%; text-align:left; background:none; border:0; cursor:pointer;
    color:var(--text); font-family:var(--sans); font-size:13px; padding:10px 11px; border-radius:9px; transition:background .15s }
  .oa-menu-item:hover { background: rgba(255,255,255,.06) }
  .oa-menu-item .oa-ic { width:16px; text-align:center; opacity:.7 }
  .oa-menu-item.danger:hover { color:#ff9c8c }

  /* modal (Drive connect) */
  .oa-modal { position:fixed; inset:0; z-index:70; display:none; align-items:center; justify-content:center; padding:24px;
    background: rgba(3,4,9,.7); -webkit-backdrop-filter: blur(6px); backdrop-filter: blur(6px); }
  .oa-modal.show { display:flex }
  .oa-sheet { position:relative; width:min(460px,100%); max-height:88vh; overflow:auto; padding:28px 28px 24px;
    background: var(--panel-solid); border:.5px solid var(--hair); border-radius:20px; box-shadow: 0 40px 120px rgba(0,0,0,.6) }
  .oa-sheet h3 { font-family:var(--serif); font-weight:500; font-size:25px; margin:0 0 4px }
  .oa-sheet .oa-lead { font-size:12.5px; color:var(--muted); line-height:1.6; margin-bottom:16px }
  .oa-sheet label { display:block; font-size:11px; letter-spacing:.1em; text-transform:uppercase; color:var(--faint); margin:14px 0 2px }
  .oa-sheet .oa-input { margin-top:4px }
  .oa-file { width:100%; margin-top:6px; font-size:12.5px; color:var(--muted) }
  .oa-x { position:absolute; top:14px; right:14px; width:28px; height:28px; border:0; border-radius:8px; cursor:pointer;
    background: rgba(255,255,255,.06); color:var(--muted); font-size:13px } .oa-x:hover { background: rgba(255,255,255,.12); color:var(--text) }
  .oa-status { font-size:12.5px; padding:11px 13px; border-radius:11px; background: rgba(255,255,255,.04); border:.5px solid var(--hair); margin-bottom:6px; line-height:1.5 }
  .oa-dot { display:inline-block; width:8px; height:8px; border-radius:50%; margin-right:7px; vertical-align:middle }
  .oa-row { display:flex; gap:10px; margin-top:18px } .oa-row .oa-btn { margin-top:0 }
  .oa-btn-ghost { background: rgba(255,255,255,.05); color:var(--text); border:.5px solid var(--hair) }
  .oa-btn-ghost:hover { filter:none; background: rgba(255,255,255,.1) }

  /* toast */
  .oa-toast { position:fixed; left:50%; bottom:26px; transform:translateX(-50%) translateY(10px); z-index:80;
    background: var(--panel-solid); border:.5px solid var(--hair); color:var(--text); font-size:13px; letter-spacing:.02em;
    padding:11px 18px; border-radius:999px; -webkit-backdrop-filter: blur(14px); backdrop-filter: blur(14px);
    box-shadow:0 14px 40px rgba(0,0,0,.5); opacity:0; transition: opacity .3s, transform .3s; pointer-events:none }
  .oa-toast.show { opacity:1; transform:translateX(-50%) translateY(0) }
  `);

  // ── gate ───────────────────────────────────────────────────────────────────
  async function gate(onAuthed) {
    onAuthedCb = onAuthed;
    let status;
    try { status = await D.status(); }
    catch (e) {
      console.error('Authentication service unavailable:', e);
      showUnavailable();
      return;
    }

    if (status.authenticated && status.user) {
      afterAuth(status.user, { descend: false });
      return;
    }
    showLogin(status);
  }

  function showUnavailable() {
    document.documentElement.classList.add('orbe-auth');
    const overlay = elx('div', null); overlay.id = 'orbe-auth';
    const card = elx('div', 'oa-card');
    card.appendChild(elx('div', 'oa-brand', 'Orbe'));
    card.appendChild(elx('div', 'oa-tag', 'No se pudo conectar con el servidor.'));
    const row = elx('div', 'oa-row');
    const retry = elx('button', 'oa-btn oa-btn-ghost', 'Reintentar');
    const demo = elx('button', 'oa-btn', 'Abrir modo demo');
    retry.addEventListener('click', () => location.reload());
    demo.addEventListener('click', () => { location.href = location.pathname + '?demo=1'; });
    row.appendChild(retry); row.appendChild(demo); card.appendChild(row);
    overlay.appendChild(card); document.body.appendChild(overlay);
  }

  function afterAuth(user, opts) {
    currentUser = user;
    document.documentElement.classList.remove('orbe-auth');
    buildAccountMenu(user);
    if (D.startEvents) D.startEvents();
    if (!D.isDemo) maybeDriveToast();
    if (onAuthedCb) onAuthedCb(opts || { descend: false });
  }

  // ── login / setup overlay ───────────────────────────────────────────────────
  function showLogin(status) {
    document.documentElement.classList.add('orbe-auth');
    const users = (status.users && status.users.length) ? status.users
      : [{ id: null, username: '', display_name: 'Orbe', needs_setup: false }];

    const overlay = elx('div', null); overlay.id = 'orbe-auth';
    const card = elx('div', 'oa-card');
    overlay.appendChild(card);
    document.body.appendChild(overlay);

    let selected = users.length === 1 ? users[0] : null;
    render();

    function render() {
      card.innerHTML = '';
      card.appendChild(elx('div', 'oa-brand', 'Orbe'));
      card.appendChild(elx('div', 'oa-tag', 'un mundo de <b>recuerdos</b> <span class="amp">&amp;</span> <b>viajes</b>'));

      if (!selected) { renderPicker(); return; }
      renderForm();
    }

    function renderPicker() {
      const row = elx('div', 'oa-pickers');
      users.forEach((u) => {
        const b = elx('button', 'oa-pick');
        b.appendChild(elx('div', 'oa-avatar', initials(u.display_name)));
        b.appendChild(elx('span', null, u.display_name));
        b.addEventListener('click', () => { selected = u; render(); });
        row.appendChild(b);
      });
      card.appendChild(row);
    }

    function renderForm() {
      const setup = !!selected.needs_setup;

      const profile = elx('div', 'oa-profile');
      profile.appendChild(elx('div', 'oa-avatar', initials(selected.display_name)));
      const who = elx('div');
      who.appendChild(elx('div', 'oa-who-name', selected.display_name));
      who.appendChild(elx('div', 'oa-who-sub', setup ? 'Primera vez · crea tu contraseña' : 'Bienvenido de nuevo'));
      profile.appendChild(who);
      card.appendChild(profile);

      const form = elx('form', 'oa-form');
      const pass = elx('input', 'oa-input');
      pass.type = 'password'; pass.placeholder = 'Contraseña'; pass.autocomplete = setup ? 'new-password' : 'current-password';
      form.appendChild(pass);

      let confirm = null;
      if (setup) {
        confirm = elx('input', 'oa-input');
        confirm.type = 'password'; confirm.placeholder = 'Repite la contraseña'; confirm.autocomplete = 'new-password';
        form.appendChild(confirm);
      }

      const btn = elx('button', 'oa-btn', setup ? 'Crear y entrar' : 'Entrar');
      btn.type = 'submit';
      form.appendChild(btn);

      const err = elx('div', 'oa-error');
      form.appendChild(err);

      if (setup) form.appendChild(elx('div', 'oa-hint', 'Tus fotos y viajes quedarán protegidos con esta contraseña. Mínimo 8 caracteres.'));

      if (users.length > 1) {
        const back = elx('button', 'oa-back', '‹ elegir otra cuenta'); back.type = 'button';
        back.addEventListener('click', () => { selected = null; render(); });
        form.appendChild(back);
      }

      card.appendChild(form);
      setTimeout(() => pass.focus(), 60);

      form.addEventListener('submit', async (e) => {
        e.preventDefault();
        showErr(err, '');
        const pw = pass.value;
        if (setup) {
          if (pw.length < 8) return showErr(err, 'La contraseña debe tener al menos 8 caracteres.');
          if (pw !== confirm.value) return showErr(err, 'Las contraseñas no coinciden.');
        } else if (!pw) {
          return showErr(err, 'Introduce tu contraseña.');
        }

        setLoading(btn, true);
        try {
          const body = { username: selected.username, password: pw };
          if (selected.id != null) body.user_id = selected.id;
          const res = setup ? await D.setup(body) : await D.login(body);
          if (res.ok) { success(overlay, card, res.user); return; }

          if (res.status === 409 && !setup) { selected.needs_setup = true; render(); return; }
          if (res.status === 409 && setup) { selected.needs_setup = false; render(); return; }
          showErr(err, setup ? 'No se pudo crear la cuenta.' : 'Contraseña incorrecta.');
        } catch (e2) {
          showErr(err, 'No se pudo conectar. Inténtalo de nuevo.');
        } finally {
          setLoading(btn, false);
        }
      });
    }
  }

  function success(overlay, card, user) {
    card.classList.add('oa-out');
    overlay.classList.add('oa-leaving');
    setTimeout(() => {
      overlay.remove();
      afterAuth(user, { descend: true });
    }, 720);
  }

  function showErr(node, msg) { node.textContent = msg; node.classList.toggle('show', !!msg); }
  function setLoading(btn, on) {
    btn.disabled = on;
    btn.innerHTML = on ? '<span class="oa-spin"></span>' : btn.dataset.label || btn.textContent;
    if (on && !btn.dataset.label) btn.dataset.label = btn.textContent;
  }

  // ── account menu ─────────────────────────────────────────────────────────────
  function buildAccountMenu(user) {
    const host = document.querySelector('.hud-right') || document.querySelector('#hud') || document.body;
    let acc = document.getElementById('oa-account');
    if (acc) acc.remove();
    acc = elx('div', null); acc.id = 'oa-account';

    const btn = elx('button', 'oa-acc-btn', initials(user.display_name));
    btn.title = user.display_name;
    const menu = elx('div', 'oa-menu');
    menu.innerHTML =
      `<div class="oa-menu-head"><div class="oa-menu-name">${escapeHtml(user.display_name)}</div>` +
      `<div class="oa-menu-sub">@${escapeHtml(user.username)}</div></div>`;
    const drive = elx('button', 'oa-menu-item', '<span class="oa-ic">☁</span> Conectar Google Drive');
    const out = elx('button', 'oa-menu-item danger', '<span class="oa-ic">⎋</span> Cerrar sesión');
    if (D.isDemo) {
      drive.innerHTML = '<span class="oa-ic">◉</span> Salir del modo demo';
      menu.appendChild(drive);
    } else {
      menu.appendChild(drive); menu.appendChild(out);
    }
    acc.appendChild(btn); acc.appendChild(menu);
    host.appendChild(acc);

    btn.addEventListener('click', (e) => { e.stopPropagation(); menu.classList.toggle('show'); });
    document.addEventListener('click', () => menu.classList.remove('show'));
    drive.addEventListener('click', () => {
      menu.classList.remove('show');
      if (D.isDemo) location.href = location.pathname;
      else openDrivePanel();
    });
    if (!D.isDemo) out.addEventListener('click', logout);
  }

  async function logout() {
    try { await D.logout(); } catch (e) {}
    location.reload();
  }

  // ── Drive connect panel ──────────────────────────────────────────────────────
  async function openDrivePanel() {
    const modal = elx('div', 'oa-modal show');
    const sheet = elx('div', 'oa-sheet');
    modal.appendChild(sheet);
    document.body.appendChild(modal);
    const close = () => modal.remove();
    modal.addEventListener('click', (e) => { if (e.target === modal) close(); });

    sheet.innerHTML = '<button class="oa-x">✕</button><h3>Google Drive</h3>' +
      '<div class="oa-lead">Conecta <b>tu propio</b> Google Drive para sincronizar tus fotos automáticamente. ' +
      'Sube el JSON de credenciales OAuth (de Google Cloud Console) e indica la carpeta a vigilar.</div>' +
      '<div class="oa-status" id="oa-drive-status">Cargando…</div>' +
      '<label>Credenciales OAuth (client_secret.json)</label>' +
      '<input class="oa-file" id="oa-drive-file" type="file" accept="application/json,.json">' +
      '<label>ID de la carpeta de Drive</label>' +
      '<input class="oa-input" id="oa-drive-folder" placeholder="1A2B3C4D…">' +
      '<div class="oa-error" id="oa-drive-err"></div>' +
      '<div class="oa-row">' +
      '<button class="oa-btn oa-btn-ghost" id="oa-drive-save">Guardar credenciales</button>' +
      '<button class="oa-btn" id="oa-drive-connect">Conectar con Google</button>' +
      '</div>';
    sheet.querySelector('.oa-x').addEventListener('click', close);

    const statusEl = sheet.querySelector('#oa-drive-status');
    const folder = sheet.querySelector('#oa-drive-folder');
    const fileInput = sheet.querySelector('#oa-drive-file');
    const err = sheet.querySelector('#oa-drive-err');
    const saveBtn = sheet.querySelector('#oa-drive-save');
    const connectBtn = sheet.querySelector('#oa-drive-connect');

    async function refresh() {
      try {
        const s = await D.driveStatus();
        if (s.folder_id) folder.value = s.folder_id;
        let color = '#8a93a6', txt = 'Sin conectar.';
        if (s.connected) { color = '#86e08a'; txt = 'Conectado y sincronizando.'; }
        else if (s.has_credentials) { color = '#f4a259'; txt = 'Credenciales guardadas — falta autorizar con Google.'; }
        if (s.last_error) txt += ' Último error: ' + s.last_error;
        if (s.last_sync_at) txt += ' Última sync: ' + s.last_sync_at + '.';
        statusEl.innerHTML = `<span class="oa-dot" style="background:${color}"></span>${escapeHtml(txt)}`;
      } catch (e) { statusEl.textContent = 'No se pudo leer el estado.'; }
    }
    refresh();

    // Saves the filled form. Returns true on success (used by connect too).
    async function doSave() {
      showErr(err, '');
      if (!fileInput.files[0]) { showErr(err, 'Selecciona el archivo de credenciales.'); return false; }
      if (!folder.value.trim()) { showErr(err, 'Indica el ID de la carpeta.'); return false; }
      setLoading(saveBtn, true);
      try {
        const fd = new FormData();
        fd.append('credentials', fileInput.files[0]);
        fd.append('folder_id', folder.value.trim());
        const res = await D.driveCredentials(fd);
        if (!res.ok) throw new Error('save');
        await refresh();
        return true;
      } catch (e) {
        showErr(err, 'No se pudieron guardar las credenciales (¿JSON válido?).');
        return false;
      } finally { setLoading(saveBtn, false); saveBtn.textContent = 'Guardar credenciales'; }
    }
    saveBtn.addEventListener('click', doSave);

    // "Conectar con Google" used to navigate straight to /api/drive/connect:
    // with the form filled but unsaved the server bounced you to a bare
    // "upload credentials first" page. Save the form first when it's filled,
    // and verify credentials exist before leaving the app.
    connectBtn.addEventListener('click', async () => {
      showErr(err, '');
      setLoading(connectBtn, true);
      try {
        if (fileInput.files[0]) {
          if (!(await doSave())) return;
        } else {
          const s = await D.driveStatus().catch(() => null);
          if (!s || !s.has_credentials) {
            showErr(err, 'Sube primero el JSON de credenciales y el ID de carpeta, y pulsa Guardar.');
            return;
          }
          if (!folder.value.trim()) {
            showErr(err, 'Indica el ID de la carpeta.');
            return;
          }
        }
        window.location.href = '/api/drive/connect';
      } finally { setLoading(connectBtn, false); connectBtn.textContent = 'Conectar con Google'; }
    });
  }

  // Toast for the OAuth callback round-trip (?drive=connected|denied|error).
  function maybeDriveToast() {
    const p = new URLSearchParams(window.location.search);
    const d = p.get('drive');
    if (!d) return;
    const msg = d === 'connected' ? 'Google Drive conectado — sincronizando tus fotos.'
      : d === 'denied' ? 'Conexión con Drive cancelada.'
      : d === 'nocreds' ? 'Faltan las credenciales de Drive — guárdalas antes de conectar.'
      : d === 'badcreds' ? 'Las credenciales de Drive guardadas no son válidas. Vuelve a subir el JSON.'
      : 'No se pudo conectar con Drive.';
    toast(msg);
    if (d === 'nocreds' || d === 'badcreds') openDrivePanel();
    p.delete('drive');
    const qs = p.toString();
    history.replaceState(null, '', window.location.pathname + (qs ? '?' + qs : ''));
  }

  function toast(msg) {
    const t = elx('div', 'oa-toast', escapeHtml(msg));
    document.body.appendChild(t);
    requestAnimationFrame(() => t.classList.add('show'));
    setTimeout(() => { t.classList.remove('show'); setTimeout(() => t.remove(), 400); }, 4200);
  }

  // ── helpers ──────────────────────────────────────────────────────────────────
  function injectCSS(css) { const s = document.createElement('style'); s.textContent = css; document.head.appendChild(s); }
  function escapeHtml(s) { return String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c])); }

  window.OrbeAuth = { gate, logout, openDrivePanel };
})();
