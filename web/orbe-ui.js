/* orbe-ui.js — overlay UI: scrollytelling intro, country chrome, dot preview
 * popover, lightbox gallery and progressive (blurhash) image loading.
 * window.OrbeUI.init(globe).
 */
(function () {
  'use strict';
  const $ = (s) => document.querySelector(s);
  const el = (tag, cls, html) => { const e = document.createElement(tag); if (cls) e.className = cls; if (html != null) e.innerHTML = html; return e; };
  const clamp01 = (t) => Math.max(0, Math.min(1, t));
  const lerpRange = (p, a, b) => clamp01((p - a) / (b - a));
  const MONTHS = ['ene', 'feb', 'mar', 'abr', 'may', 'jun', 'jul', 'ago', 'sep', 'oct', 'nov', 'dic'];
  // ISO 3166-1 alpha-2 → flag emoji (regional indicator pair), e.g. "ES" → 🇪🇸
  const isoToFlag = (iso) => (iso || '').toUpperCase().replace(/[A-Z]/g, (c) => String.fromCodePoint(127397 + c.charCodeAt(0)));
  function fmtDate(iso) { if (!iso) return ''; const d = new Date(iso); return `${d.getDate()} ${MONTHS[d.getMonth()]} ${d.getFullYear()}`; }
  function rangeOf(photos) {
    const ds = photos.map((p) => p.taken_at).filter(Boolean).sort();
    if (!ds.length) return '';
    const a = new Date(ds[0]), b = new Date(ds[ds.length - 1]);
    if (a.getMonth() === b.getMonth() && a.getFullYear() === b.getFullYear())
      return `${a.getDate()}–${b.getDate()} ${MONTHS[a.getMonth()]} ${a.getFullYear()}`;
    return `${fmtDate(ds[0])} – ${fmtDate(ds[ds.length - 1])}`;
  }

  // ── progressive image (blurhash placeholder → rendered scene) ──────────────
  function progressive(photo, size, deferMs) {
    const wrap = el('div', 'op-img');
    const ph = el('div', 'op-img__ph');
    try { ph.style.backgroundImage = `url(${window.OrbeData.blurhashToURL(photo.blurhash, 32, 24)})`; } catch (e) {}
    const img = new Image();
    img.className = 'op-img__real'; img.alt = photo.place || '';
    img.onload = () => wrap.classList.add('loaded');
    wrap.appendChild(ph); wrap.appendChild(img);
    const load = () => { img.src = window.OrbeData.resolvePhotoImage(photo, size); };
    if (deferMs) setTimeout(load, deferMs); else load();
    return wrap;
  }

  function init(globe) {
    const app = $('#app');
    let trips = [];
    let allPhotos = [];        // every photo (for country labels + clustering)
    let countries = [];        // [{iso, name, lat, lng, count}] derived from photos
    let countryLabels = [];    // [{el, country}] one clickable label per country
    let currentCountry = null; // iso of the country currently open
    let clusters = [];
    const CLUSTER_KM = 22;     // dot clustering radius (smaller → more, finer dots)
    const tripName = (id) => (trips.find((t) => t.id === id) || {}).name || '';

    // ── scroll → intro progress ──────────────────────────────────────────────
    const intro = $('#intro'), iTitle = $('#intro-title'), iSub = $('#intro-sub'),
      iCue = $('#intro-cue'), iLine = $('#intro-line');
    let locked = false;
    function spacerRange() { return ($('#scroll-spacer').offsetHeight - window.innerHeight) || 1; }
    function onScroll() {
      if (locked) return;
      const p = clamp01(window.scrollY / spacerRange());
      globe.setIntroProgress(p);
      paintIntro(p);
      if (p >= 0.985) lock();
    }
    function paintIntro(p) {
      intro.style.opacity = p >= 0.985 ? 0 : 1;
      iTitle.style.opacity = (1 - lerpRange(p, 0.42, 0.62)).toFixed(3);
      iTitle.style.transform = `translateY(${(-p * 30).toFixed(1)}px) scale(${(1 + p * 0.14).toFixed(3)})`;
      iSub.style.opacity = (1 - lerpRange(p, 0.5, 0.7)).toFixed(3);
      iLine.style.opacity = (lerpRange(p, 0.28, 0.46) * (1 - lerpRange(p, 0.78, 0.92))).toFixed(3);
      iCue.style.opacity = (1 - lerpRange(p, 0.05, 0.28)).toFixed(3);
    }
    function lock() {
      if (locked) return; locked = true;
      document.documentElement.classList.add('orbe-locked');
      intro.style.opacity = 0; intro.style.pointerEvents = 'none';
      globe.enterInteractive();
    }
    function unlock() {
      locked = false;
      document.documentElement.classList.remove('orbe-locked');
      intro.style.pointerEvents = '';
      window.scrollTo(0, 0);
      paintIntro(0);
      // resetToIntro forces the globe back to the space view from any phase;
      // setIntroProgress(0) alone is ignored while in country/flying.
      globe.resetToIntro();
    }
    window.addEventListener('scroll', onScroll, { passive: true });
    window.addEventListener('resize', onScroll);
    paintIntro(0);

    $('#intro-skip').addEventListener('click', (e) => { e.preventDefault(); window.scrollTo(0, 0); lock(); });

    // ── country labels (one per visited country, guides the first click) ─────
    function buildCountryLabels() {
      for (const l of countryLabels) l.el.remove();
      countryLabels = countries.map((c) => {
        const btn = el('button', 'es-label',
          '<span class="es-dot"></span><span class="es-flag">' + isoToFlag(c.iso) + '</span>' + c.name);
        btn.addEventListener('click', () => startCountry(c.iso));
        app.appendChild(btn);
        return { el: btn, country: c };
      });
    }
    // Recompute the visited countries from the photo set and refresh the globe
    // highlight, fly routing and labels.
    function rebuildCountries() {
      countries = window.OrbeData.groupByCountry(allPhotos);
      globe.setVisited(allPhotos, countries);
      buildCountryLabels();
    }
    async function bootstrap() {
      trips = await window.OrbeData.fetchTrips();
      allPhotos = await window.OrbeData.fetchPhotos({});
      rebuildCountries();
      if (window.OrbeData.isDemo) {
        const badge = el('div', 'orbe-mode', 'Modo demo · datos sintéticos');
        document.body.appendChild(badge);
      }
    }

    function showDataError(error) {
      console.error('Unable to load album data:', error);
      $('#orbe-loading').classList.add('done');
      const overlay = el('div', 'orbe-error');
      overlay.innerHTML =
        '<div class="orbe-error__card"><h2>No se pudo cargar el álbum</h2>' +
        '<p>El servidor no devolvió los viajes y fotos. Orbe no sustituye datos reales por ejemplos sin avisar.</p>' +
        '<div class="orbe-error__actions"><a class="primary" href="?demo=1">Abrir demo explícita</a>' +
        '<a href="/">Reintentar</a></div></div>';
      document.body.appendChild(overlay);
    }

    // Cinematic descent into the globe, reused as the login→app transition: it
    // drives the same scroll-based intro programmatically, so onScroll does the
    // rest (camera zoom, title fade, and the final lock()/enterInteractive).
    function descend() {
      const target = spacerRange();
      const t0 = performance.now(), dur = 2600;
      (function step(now) {
        const k = clamp01((now - t0) / dur);
        const e = k < 0.5 ? 2 * k * k : 1 - Math.pow(-2 * k + 2, 2) / 2;
        window.scrollTo(0, e * target);
        if (k < 1) requestAnimationFrame(step);
      })(performance.now());
    }

    // Gate the data load behind authentication. A returning user lands on the
    // normal scroll-intro; a fresh login gets the automatic descent as a reward.
    function startApp(opts) {
      bootstrap()
        .then(() => { if (opts && opts.descend) setTimeout(descend, 140); })
        .catch(showDataError);
    }
    if (window.OrbeAuth && window.OrbeAuth.gate) window.OrbeAuth.gate(startApp);
    else startApp({ descend: false });

    // ── HUD return-to-space ──────────────────────────────────────────────────
    $('#hud-return').addEventListener('click', () => { closePreview(); closeLightbox(); unlock(); });

    // ── country chrome ───────────────────────────────────────────────────────
    $('#country-back').addEventListener('click', () => { closePreview(); globe.resetToGlobe(); });

    // ── phase chrome toggling ────────────────────────────────────────────────
    globe.on('phase', (ph) => {
      document.documentElement.dataset.phase = ph;
      if (ph !== 'country') { closePreview(); hideTip(); }
    });
    globe.on('ready', () => { $('#orbe-loading').classList.add('done'); });

    // ── country flow ─────────────────────────────────────────────────────────
    globe.on('countryclick', (iso) => startCountry(iso));
    function startCountry(iso) { if (globe.phase === 'globe') globe.flyToCountry(iso); }

    globe.on('countryenter', (iso) => { currentCountry = iso; loadCountry(iso); });
    function loadCountry(iso) {
      // Rebuilding clusters disposes the old marker meshes; drop any popover/tip
      // still anchored to them so they don't get orphaned (e.g. on SSE refresh).
      closePreview(); hideTip();
      const photos = allPhotos.filter((p) => p.country_iso === iso);
      clusters = window.OrbeData.clusterPhotos(photos, CLUSTER_KM);
      globe.showClusters(clusters, iso);
      const tripIds = new Set();
      for (const p of photos) if (p.trip_id != null) tripIds.add(p.trip_id);
      $('#country-flag').textContent = isoToFlag(iso);
      $('#country-name').textContent = window.OrbeData.countryName(iso);
      $('#country-stats').textContent =
        `${photos.length} fotos · ${clusters.length} lugares · ${tripIds.size} viajes`;
    }

    // ── SSE live additions ───────────────────────────────────────────────────
    // A new photo can introduce a new country, shift a centroid or add a dot.
    // Debounce so a burst of additions (e.g. a resync) triggers one refresh.
    let sseTimer = null;
    window.addEventListener('orbe-photo-added', () => {
      clearTimeout(sseTimer);
      sseTimer = setTimeout(refreshAll, 400);
    });
    async function refreshAll() {
      trips = await window.OrbeData.fetchTrips();
      allPhotos = await window.OrbeData.fetchPhotos({});
      rebuildCountries();
      if (globe.phase === 'country' && currentCountry) loadCountry(currentCountry);
    }

    // ── dot hover tooltip (lightweight) ──────────────────────────────────────
    globe.on('clusterhover', (c) => {
      if (previewOpen) return;
      if (!c) { hideTip(); return; }
      showTip(c);
    });
    const tip = el('div', 'op-tip'); app.appendChild(tip);
    let tipCluster = null;
    function showTip(c) { tipCluster = c; tip.textContent = `${c.place} · ${c.count}`; tip.classList.add('show'); }
    function hideTip() { tipCluster = null; tip.classList.remove('show'); }

    // ── preview popover ──────────────────────────────────────────────────────
    const pop = el('div', 'op-pop');
    pop.innerHTML = `
      <button class="op-pop__x" aria-label="Cerrar">✕</button>
      <div class="op-pop__place"></div>
      <div class="op-pop__meta"></div>
      <div class="op-pop__grid"></div>
      <button class="op-pop__album">Ver álbum completo <span>→</span></button>`;
    app.appendChild(pop);
    pop.querySelector('.op-pop__x').addEventListener('click', closePreview);
    let previewOpen = false, previewCluster = null;
    pop.querySelector('.op-pop__album').addEventListener('click', () => { if (previewCluster) openLightbox(previewCluster, 0); });

    globe.on('clusterclick', (c) => openPreview(c));
    function openPreview(c) {
      previewCluster = c; previewOpen = true; hideTip();
      pop.querySelector('.op-pop__place').textContent = c.place;
      pop.querySelector('.op-pop__meta').textContent = `${c.count} fotos · ${rangeOf(c.photos)}`;
      const grid = pop.querySelector('.op-pop__grid'); grid.innerHTML = '';
      const shown = c.photos.slice(0, 6);
      shown.forEach((p, i) => {
        const cell = el('button', 'op-pop__cell');
        cell.appendChild(progressive(p, 'thumb'));
        if (i === 5 && c.count > 6) cell.appendChild(el('span', 'op-pop__more', `+${c.count - 5}`));
        cell.addEventListener('click', () => openLightbox(c, i));
        grid.appendChild(cell);
      });
      pop.classList.add('show');
    }
    function closePreview() {
      previewOpen = false; previewCluster = null;
      pop.classList.remove('show');
      pop.style.opacity = ''; // tickAnchors sets opacity inline; clear it so the CSS class governs visibility
    }

    // ── lightbox ─────────────────────────────────────────────────────────────
    const lb = el('div', 'op-lb');
    lb.innerHTML = `
      <button class="op-lb__x" aria-label="Cerrar">✕</button>
      <button class="op-lb__nav op-lb__prev" aria-label="Anterior">‹</button>
      <div class="op-lb__stage"></div>
      <button class="op-lb__nav op-lb__next" aria-label="Siguiente">›</button>
      <div class="op-lb__bar">
        <div class="op-lb__cap"></div>
        <div class="op-lb__strip"></div>
      </div>`;
    app.appendChild(lb);
    let lbCluster = null, lbIndex = 0, lbOpen = false;
    lb.querySelector('.op-lb__x').addEventListener('click', closeLightbox);
    lb.querySelector('.op-lb__prev').addEventListener('click', () => stepLb(-1));
    lb.querySelector('.op-lb__next').addEventListener('click', () => stepLb(1));
    lb.addEventListener('click', (e) => { if (e.target === lb) closeLightbox(); });
    window.addEventListener('keydown', (e) => {
      if (!lbOpen) return;
      if (e.key === 'Escape') closeLightbox();
      else if (e.key === 'ArrowLeft') stepLb(-1);
      else if (e.key === 'ArrowRight') stepLb(1);
    });
    function openLightbox(c, idx) {
      lbCluster = c; lbIndex = idx; lbOpen = true;
      buildStrip(); renderLb();
      lb.classList.add('show');
    }
    function closeLightbox() { lbOpen = false; lb.classList.remove('show'); }
    function stepLb(d) { if (!lbCluster) return; lbIndex = (lbIndex + d + lbCluster.photos.length) % lbCluster.photos.length; renderLb(); }
    function buildStrip() {
      const strip = lb.querySelector('.op-lb__strip'); strip.innerHTML = '';
      lbCluster.photos.forEach((p, i) => {
        const t = el('button', 'op-lb__thumb');
        t.appendChild(progressive(p, 'thumb'));
        t.addEventListener('click', () => { lbIndex = i; renderLb(); });
        strip.appendChild(t);
      });
    }
    function renderLb() {
      const p = lbCluster.photos[lbIndex];
      const stage = lb.querySelector('.op-lb__stage'); stage.innerHTML = '';
      const fig = progressive(p, 'full', 140); fig.classList.add('op-lb__img');
      stage.appendChild(fig);
      lb.querySelector('.op-lb__cap').innerHTML =
        `<div class="op-lb__cap-place">${p.place}</div>` +
        `<div class="op-lb__cap-sub">${[p.caption, fmtDate(p.taken_at), tripName(p.trip_id)].filter(Boolean).join(' · ')}</div>` +
        `<div class="op-lb__count">${lbIndex + 1} / ${lbCluster.photos.length}</div>`;
      const thumbs = lb.querySelectorAll('.op-lb__thumb');
      thumbs.forEach((t, i) => t.classList.toggle('active', i === lbIndex));
      const act = thumbs[lbIndex]; if (act) act.scrollIntoView ? null : null;
      const strip = lb.querySelector('.op-lb__strip');
      if (act) strip.scrollLeft = act.offsetLeft - strip.clientWidth / 2 + act.clientWidth / 2;
    }

    // ── per-frame: anchor popover/tip/label to the globe ─────────────────────
    function tickAnchors() {
      // country labels in globe phase, with greedy de-overlap so neighbouring
      // countries (Europe) don't stack — labels are count-desc, so the country
      // with more photos is placed first and wins the spot.
      if (globe.phase === 'globe') {
        const placed = [];
        for (const l of countryLabels) {
          const s = globe.latLngScreenPos(l.country.lat, l.country.lng, 1.05);
          let ok = !!(s && s.visible);
          if (ok) {
            for (const q of placed) {
              if (Math.abs(q.x - s.x) < 46 && Math.abs(q.y - s.y) < 30) { ok = false; break; }
            }
          }
          if (ok) {
            l.el.style.display = 'flex';
            l.el.style.left = s.x + 'px'; l.el.style.top = s.y + 'px';
            placed.push(s);
          } else l.el.style.display = 'none';
        }
      } else {
        for (const l of countryLabels) l.el.style.display = 'none';
      }

      // tooltip follows hovered cluster
      if (tipCluster && globe.phase === 'country') {
        const s = globe.clusterScreenPos(tipCluster);
        if (s && s.visible) { tip.style.left = s.x + 'px'; tip.style.top = (s.y - 22) + 'px'; }
        else hideTip();
      }
      // preview popover follows its dot
      if (previewOpen && previewCluster) {
        const s = globe.clusterScreenPos(previewCluster);
        if (s && s.visible) {
          pop.style.opacity = 1;
          const w = pop.offsetWidth, h = pop.offsetHeight;
          let x = s.x - w / 2, y = s.y - h - 26;
          x = Math.max(14, Math.min(window.innerWidth - w - 14, x));
          if (y < 70) y = s.y + 26;
          pop.style.left = x + 'px'; pop.style.top = y + 'px';
        } else { pop.style.opacity = 0.15; }
      }
      requestAnimationFrame(tickAnchors);
    }
    requestAnimationFrame(tickAnchors);
  }

  window.OrbeUI = { init, progressive };
})();
