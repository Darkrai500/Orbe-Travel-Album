/* orbe-data.js — API client plus an explicit, opt-in demo dataset for Orbe.
 *
 * The normal mode always uses the Go/PostgreSQL backend and surfaces failures;
 * it never substitutes synthetic content. Add `?demo=1` to the URL to opt into
 * the deterministic dataset below. Its JSON shape mirrors internal/db/queries.go:
 *
 *   Photo { id, source_id, filename, taken_at, lat, lng, alt, country_iso,
 *           place, caption, trip_id, blurhash, width, height,
 *           url_thumb, url_medium, url_full, created_at }
 *   Trip  { id, name, start_date, end_date, cover_photo_id }
 *
 * Photos have no real pixels yet, so url_thumb/medium/full are sentinel URIs
 * (orbe://photo/{id}/{size}); resolvePhotoImage() renders a deterministic
 * abstract scene on demand. blurhash is a genuine BlurHash string encoded from
 * a 32×24 render of that same scene, so progressive loading is the real thing.
 */
(function () {
  'use strict';

  const DEMO_MODE = new URLSearchParams(window.location.search).get('demo') === '1';

  // ── seeded PRNG ────────────────────────────────────────────────────────────
  function mulberry32(a) {
    return function () {
      a |= 0; a = (a + 0x6D2B79F5) | 0;
      let t = Math.imul(a ^ (a >>> 15), 1 | a);
      t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
  }
  function hashStr(s) {
    let h = 2166136261;
    for (let i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 16777619); }
    return h >>> 0;
  }

  // ── BlurHash (encode + decode, reference algorithm) ─────────────────────────
  const B83 = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz#$%*+,-.:;=?@[]^_{|}~';
  function enc83(n, len) {
    let r = '';
    for (let i = 1; i <= len; i++) {
      const d = Math.floor(n / Math.pow(83, len - i)) % 83;
      r += B83[d];
    }
    return r;
  }
  function dec83(s) { let v = 0; for (const c of s) v = v * 83 + B83.indexOf(c); return v; }
  const sRGB2lin = (v) => { const x = v / 255; return x <= 0.04045 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); };
  const lin2sRGB = (v) => {
    const x = Math.max(0, Math.min(1, v));
    return Math.round((x <= 0.0031308 ? x * 12.92 : 1.055 * Math.pow(x, 1 / 2.4) - 0.055) * 255);
  };
  const signPow = (v, e) => (v < 0 ? -1 : 1) * Math.pow(Math.abs(v), e);

  function blurEncode(px, w, h, cx, cy) {
    const factors = [];
    for (let y = 0; y < cy; y++) {
      for (let x = 0; x < cx; x++) {
        const norm = x === 0 && y === 0 ? 1 : 2;
        let r = 0, g = 0, b = 0;
        for (let i = 0; i < w; i++) {
          for (let j = 0; j < h; j++) {
            const basis = norm * Math.cos((Math.PI * x * i) / w) * Math.cos((Math.PI * y * j) / h);
            const k = 4 * (i + j * w);
            r += basis * sRGB2lin(px[k]);
            g += basis * sRGB2lin(px[k + 1]);
            b += basis * sRGB2lin(px[k + 2]);
          }
        }
        const s = 1 / (w * h);
        factors.push([r * s, g * s, b * s]);
      }
    }
    const dc = factors[0], ac = factors.slice(1);
    let hash = enc83((cx - 1) + (cy - 1) * 9, 1);
    let maxVal = 1;
    if (ac.length) {
      let am = 0;
      for (const f of ac) am = Math.max(am, Math.abs(f[0]), Math.abs(f[1]), Math.abs(f[2]));
      const q = Math.max(0, Math.min(82, Math.floor(am * 166 - 0.5)));
      maxVal = (q + 1) / 166;
      hash += enc83(q, 1);
    } else hash += enc83(0, 1);
    hash += enc83((lin2sRGB(dc[0]) << 16) + (lin2sRGB(dc[1]) << 8) + lin2sRGB(dc[2]), 4);
    for (const f of ac) {
      const r = Math.max(0, Math.min(18, Math.floor(signPow(f[0] / maxVal, 0.5) * 9 + 9.5)));
      const g = Math.max(0, Math.min(18, Math.floor(signPow(f[1] / maxVal, 0.5) * 9 + 9.5)));
      const b = Math.max(0, Math.min(18, Math.floor(signPow(f[2] / maxVal, 0.5) * 9 + 9.5)));
      hash += enc83(r * 19 * 19 + g * 19 + b, 2);
    }
    return hash;
  }

  function blurDecode(hash, w, h, punch) {
    punch = punch || 1;
    const sizeFlag = dec83(hash[0]);
    const numX = (sizeFlag % 9) + 1, numY = Math.floor(sizeFlag / 9) + 1;
    const maxValue = (dec83(hash[1]) + 1) / 166 * punch;
    const colors = [];
    for (let i = 0; i < numX * numY; i++) {
      if (i === 0) {
        const v = dec83(hash.substring(2, 6));
        colors.push([sRGB2lin((v >> 16) & 255), sRGB2lin((v >> 8) & 255), sRGB2lin(v & 255)]);
      } else {
        const v = dec83(hash.substring(4 + i * 2, 6 + i * 2));
        const r = Math.floor(v / (19 * 19)), g = Math.floor(v / 19) % 19, b = v % 19;
        colors.push([
          signPow((r - 9) / 9, 2) * maxValue,
          signPow((g - 9) / 9, 2) * maxValue,
          signPow((b - 9) / 9, 2) * maxValue,
        ]);
      }
    }
    const out = new Uint8ClampedArray(w * h * 4);
    for (let y = 0; y < h; y++) {
      for (let x = 0; x < w; x++) {
        let r = 0, g = 0, b = 0;
        for (let j = 0; j < numY; j++) {
          for (let i = 0; i < numX; i++) {
            const basis = Math.cos((Math.PI * x * i) / w) * Math.cos((Math.PI * y * j) / h);
            const c = colors[i + j * numX];
            r += c[0] * basis; g += c[1] * basis; b += c[2] * basis;
          }
        }
        const k = 4 * (x + y * w);
        out[k] = lin2sRGB(r); out[k + 1] = lin2sRGB(g); out[k + 2] = lin2sRGB(b); out[k + 3] = 255;
      }
    }
    return out;
  }

  // Render a blurhash into a canvas (used for progressive placeholders).
  function blurhashToCanvas(hash, w, h, punch) {
    const data = blurDecode(hash, w, h, punch);
    const c = document.createElement('canvas');
    c.width = w; c.height = h;
    const img = new ImageData(data, w, h);
    c.getContext('2d').putImageData(img, 0, 0);
    return c;
  }

  // ── procedural abstract "scene" renderer (stands in for real photos) ───────
  function lerp(a, b, t) { return a + (b - a) * t; }
  function hex2rgb(h) { const n = parseInt(h.slice(1), 16); return [(n >> 16) & 255, (n >> 8) & 255, n & 255]; }
  function rgb2css(c) { return `rgb(${c[0] | 0},${c[1] | 0},${c[2] | 0})`; }
  function mix(a, b, t) { return [lerp(a[0], b[0], t), lerp(a[1], b[1], t), lerp(a[2], b[2], t)]; }
  function shade(c, f) { return f < 0 ? mix(c, [0, 0, 0], -f) : mix(c, [255, 255, 255], f); }

  // Ridge silhouette via midpoint displacement.
  function ridge(rng, n, rough) {
    const pts = new Array(n + 1).fill(0);
    pts[0] = rng() * 0.4; pts[n] = rng() * 0.4;
    let step = n, amp = rough;
    while (step > 1) {
      const half = step / 2;
      for (let i = half; i < n; i += step) {
        pts[i] = (pts[i - half] + pts[i + half]) / 2 + (rng() - 0.5) * amp;
      }
      step = half; amp *= 0.5;
    }
    return pts.map((p) => Math.max(0, Math.min(1, p)));
  }

  // Deterministic scene. pal = [skyTop, skyBottom, ground, accent].
  function renderScene(ctx, w, h, seed, pal, detail) {
    const rng = mulberry32(seed);
    const skyTop = hex2rgb(pal[0]), skyBot = hex2rgb(pal[1]);
    const ground = hex2rgb(pal[2]), accent = hex2rgb(pal[3]);
    const horizon = Math.round(h * lerp(0.52, 0.66, rng()));

    // sky
    const sky = ctx.createLinearGradient(0, 0, 0, horizon);
    sky.addColorStop(0, rgb2css(skyTop));
    sky.addColorStop(1, rgb2css(shade(skyBot, 0.04)));
    ctx.fillStyle = sky; ctx.fillRect(0, 0, w, horizon);

    // sun / light bloom
    const sunX = w * lerp(0.18, 0.82, rng());
    const sunY = horizon * lerp(0.45, 0.95, rng());
    const sunR = h * lerp(0.28, 0.5, rng());
    const glow = ctx.createRadialGradient(sunX, sunY, 0, sunX, sunY, sunR);
    glow.addColorStop(0, rgb2css(shade(accent, 0.45)));
    glow.addColorStop(0.4, rgb2css(accent));
    glow.addColorStop(1, 'rgba(0,0,0,0)');
    ctx.globalCompositeOperation = 'lighter';
    ctx.fillStyle = glow; ctx.fillRect(0, 0, w, horizon + h * 0.1);
    ctx.globalCompositeOperation = 'source-over';

    // far mountain layers
    const layers = 2 + Math.floor(rng() * 2);
    for (let L = 0; L < layers; L++) {
      const t = L / Math.max(1, layers - 1);
      const baseY = horizon - h * lerp(0.14, 0.0, t) * (1 - t * 0.3);
      const amp = h * lerp(0.16, 0.05, t);
      const n = 32;
      const r = ridge(rng, n, 1);
      const col = mix(shade(accent, -0.35), shade(ground, -0.2), t);
      ctx.fillStyle = rgb2css(shade(col, lerp(-0.1, -0.4, t)));
      ctx.beginPath();
      ctx.moveTo(0, horizon);
      for (let i = 0; i <= n; i++) {
        const x = (i / n) * w;
        const y = baseY - r[i] * amp;
        ctx.lineTo(x, y);
      }
      ctx.lineTo(w, horizon); ctx.closePath(); ctx.fill();
    }

    // ground / water
    const gr = ctx.createLinearGradient(0, horizon, 0, h);
    gr.addColorStop(0, rgb2css(shade(ground, 0.08)));
    gr.addColorStop(1, rgb2css(shade(ground, -0.45)));
    ctx.fillStyle = gr; ctx.fillRect(0, horizon, w, h - horizon);

    // reflection streak of the sun on water
    if (rng() > 0.4) {
      ctx.globalCompositeOperation = 'lighter';
      const refl = ctx.createLinearGradient(0, horizon, 0, h);
      refl.addColorStop(0, rgb2css(shade(accent, 0.1)));
      refl.addColorStop(1, 'rgba(0,0,0,0)');
      ctx.fillStyle = refl;
      ctx.fillRect(sunX - sunR * 0.18, horizon, sunR * 0.36, h - horizon);
      ctx.globalCompositeOperation = 'source-over';
    }

    if (detail) {
      // grain
      const g = ctx.getImageData(0, 0, w, h);
      const d = g.data;
      for (let i = 0; i < d.length; i += 4) {
        const nz = (rng() - 0.5) * 14;
        d[i] += nz; d[i + 1] += nz; d[i + 2] += nz;
      }
      ctx.putImageData(g, 0, 0);
      // vignette
      const vg = ctx.createRadialGradient(w / 2, h / 2, h * 0.3, w / 2, h / 2, h * 0.85);
      vg.addColorStop(0, 'rgba(0,0,0,0)');
      vg.addColorStop(1, 'rgba(0,0,0,0.34)');
      ctx.fillStyle = vg; ctx.fillRect(0, 0, w, h);
    }
  }

  // ── city / place catalogue (real Spanish locations) ────────────────────────
  // pal: [skyTop, skyBottom, ground, accent]
  const PLACES = [
    { key: 'granada',  place: 'Granada · La Alhambra',     lat: 37.1761, lng: -3.5881, trip: 1, n: 9, pal: ['#2a1a3e', '#b5446e', '#f4a259', '#ffd27d'] },
    { key: 'sevilla',  place: 'Sevilla · Plaza de España',  lat: 37.3772, lng: -5.9869, trip: 1, n: 7, pal: ['#3a2550', '#e0703a', '#caa05a', '#ffd9a0'] },
    { key: 'cordoba',  place: 'Córdoba · La Mezquita',      lat: 37.8790, lng: -4.7794, trip: 1, n: 6, pal: ['#27304a', '#c66b3d', '#8a7a4a', '#f3b25e'] },
    { key: 'ronda',    place: 'Ronda · El Tajo',            lat: 36.7423, lng: -5.1640, trip: 1, n: 5, pal: ['#243a52', '#5c7a52', '#7d6a48', '#e8b06a'] },

    { key: 'sansebastian', place: 'San Sebastián · La Concha', lat: 43.3183, lng: -1.9812, trip: 2, n: 8, pal: ['#33506b', '#6f93a8', '#2f6d6a', '#bfe3e0'] },
    { key: 'picos',    place: 'Picos de Europa',            lat: 43.1959, lng: -4.8543, trip: 2, n: 7, pal: ['#3b4f5e', '#7a98a0', '#3a5a44', '#cfeede'] },
    { key: 'santiago', place: 'Santiago de Compostela',     lat: 42.8805, lng: -8.5456, trip: 2, n: 6, pal: ['#39404f', '#6d7686', '#46564f', '#d8c9a8'] },

    { key: 'barcelona', place: 'Barcelona · Sagrada Família', lat: 41.4036, lng: 2.1744, trip: 3, n: 9, pal: ['#22324f', '#3f7ca8', '#c98b54', '#ffd58a'] },
    { key: 'valencia',  place: 'València · Ciutat de les Arts', lat: 39.4540, lng: -0.3530, trip: 3, n: 7, pal: ['#1f4a63', '#39a0b8', '#d8c79a', '#a9f0ec'] },
    { key: 'ibiza',     place: 'Eivissa · Cala Comte',      lat: 38.9596, lng: 1.2230, trip: 3, n: 8, pal: ['#1c5e72', '#33b6c4', '#e6dcc0', '#ffc8a8'] },

    { key: 'madrid',   place: 'Madrid · El Retiro',         lat: 40.4153, lng: -3.6844, trip: 4, n: 8, pal: ['#2c2746', '#c06a4e', '#6f7a4e', '#ffce86'] },
    { key: 'toledo',   place: 'Toledo · Mirador del Valle', lat: 39.8560, lng: -4.0190, trip: 4, n: 6, pal: ['#2a2740', '#caa24f', '#8a6a3e', '#ffd98a'] },
    { key: 'cuenca',   place: 'Cuenca · Casas Colgadas',    lat: 40.0760, lng: -2.1290, trip: 4, n: 5, pal: ['#283246', '#c1683f', '#386b66', '#f0b86a'] },

    { key: 'teide',    place: 'Tenerife · Teide',           lat: 28.2724, lng: -16.6425, trip: 5, n: 7, pal: ['#241c33', '#7a3b4a', '#4a3a3f', '#e69a6a'] },

    // international destinations — the globe is for the whole world
    { key: 'lisboa', iso: 'PT', place: 'Lisboa · Alfama',     lat: 38.7223, lng: -9.1393,  trip: 6, n: 8, pal: ['#2a2440', '#d9794a', '#c7a45e', '#ffd9a0'] },
    { key: 'oporto', iso: 'PT', place: 'Oporto · Ribeira',    lat: 41.1408, lng: -8.6116,  trip: 6, n: 6, pal: ['#26304a', '#b85c43', '#9a7a4e', '#f0b870'] },
    { key: 'paris',  iso: 'FR', place: 'París · Montmartre',  lat: 48.8867, lng: 2.3431,   trip: 6, n: 9, pal: ['#2b2a44', '#6f7aa8', '#8a8a6a', '#e8d6a0'] },
    { key: 'roma',   iso: 'IT', place: 'Roma · Trastevere',   lat: 41.8896, lng: 12.4731,  trip: 6, n: 7, pal: ['#33263a', '#c06a3f', '#b08a4a', '#ffce86'] },
  ];

  const TRIPS = [
    { id: 1, name: 'Andalucía en primavera', start_date: '2023-04-08', end_date: '2023-04-16', cover_photo_id: null },
    { id: 2, name: 'El norte verde',         start_date: '2023-08-02', end_date: '2023-08-12', cover_photo_id: null },
    { id: 3, name: 'Mediterráneo',           start_date: '2024-06-20', end_date: '2024-06-30', cover_photo_id: null },
    { id: 4, name: 'Escapadas de otoño',     start_date: '2024-10-10', end_date: '2024-10-15', cover_photo_id: null },
    { id: 5, name: 'Islas Canarias',         start_date: '2025-02-15', end_date: '2025-02-22', cover_photo_id: null },
    { id: 6, name: 'Escapada europea',       start_date: '2025-05-03', end_date: '2025-05-14', cover_photo_id: null },
  ];

  const CAPTIONS = [
    'La luz de esa tarde', 'No queríamos irnos', 'Café y mapas', 'Otra vez perdidos (a propósito)',
    'El mejor sitio del viaje', 'Aquí dijimos "volvemos"', 'Sin filtros', 'Justo antes de la tormenta',
    'Encontramos el rincón', 'La brújula no ayudó', 'El silencio de la mañana', 'Subimos hasta arriba',
    null, null,
  ];

  // ── build the photo dataset ────────────────────────────────────────────────
  function buildPhotos() {
    const photos = [];
    let id = 1;
    const encCanvas = document.createElement('canvas');
    encCanvas.width = 32; encCanvas.height = 24;
    const ectx = encCanvas.getContext('2d', { willReadFrequently: true });

    for (const pl of PLACES) {
      const trip = TRIPS.find((t) => t.id === pl.trip);
      for (let k = 0; k < pl.n; k++) {
        const seed = hashStr(pl.key + ':' + k) >>> 0;
        const rng = mulberry32(seed);
        // jitter around the place (keeps photos clustered but spread on terrain)
        const dLat = (rng() - 0.5) * 0.06;
        const dLng = (rng() - 0.5) * 0.08;
        // slight per-photo palette variation
        const pal = pl.pal.slice();
        // taken_at within the trip range
        const start = new Date(trip.start_date).getTime();
        const end = new Date(trip.end_date).getTime();
        const taken = new Date(start + rng() * (end - start));
        const takenISO = taken.toISOString().replace(/\.\d{3}Z$/, 'Z');

        renderScene(ectx, 32, 24, seed, pal, false);
        const px = ectx.getImageData(0, 0, 32, 24).data;
        const blurhash = blurEncode(px, 32, 24, 4, 3);

        photos.push({
          id,
          source_id: (seed.toString(16) + 'a1b2c3d4').slice(0, 32),
          filename: pl.key + '_' + String(k + 1).padStart(3, '0') + '.webp',
          taken_at: takenISO,
          lat: +(pl.lat + dLat).toFixed(6),
          lng: +(pl.lng + dLng).toFixed(6),
          alt: null,
          country_iso: pl.iso || 'ES',
          place: pl.place,
          caption: CAPTIONS[(seed >>> 3) % CAPTIONS.length],
          trip_id: pl.trip,
          blurhash,
          width: 1600,
          height: 1067,
          url_thumb: 'orbe://photo/' + id + '/thumb',
          url_medium: 'orbe://photo/' + id + '/medium',
          url_full: 'orbe://photo/' + id + '/full',
          created_at: takenISO,
          _seed: seed,
          _pal: pal,
        });
        id++;
      }
    }
    // assign trip cover photos
    for (const t of TRIPS) {
      const first = photos.find((p) => p.trip_id === t.id);
      if (first) t.cover_photo_id = first.id;
    }
    return photos;
  }

  const PHOTOS = buildPhotos();
  const PHOTO_BY_ID = new Map(PHOTOS.map((p) => [p.id, p]));

  // ── render cache for sentinel image URLs ───────────────────────────────────
  const SIZES = { thumb: [320, 214], medium: [900, 600], full: [1600, 1067] };
  const renderCache = new Map();
  function resolvePhotoImage(photo, size) {
    const key = photo.id + ':' + size;
    if (renderCache.has(key)) return renderCache.get(key);
    const [w, h] = SIZES[size] || SIZES.medium;
    const c = document.createElement('canvas');
    c.width = w; c.height = h;
    renderScene(c.getContext('2d'), w, h, photo._seed, photo._pal, size !== 'thumb');
    const url = c.toDataURL('image/jpeg', size === 'full' ? 0.9 : 0.82);
    renderCache.set(key, url);
    return url;
  }

  // ── proximity clustering (great-circle, greedy) ────────────────────────────
  function haversineKm(a, b) {
    const R = 6371, toR = Math.PI / 180;
    const dLat = (b.lat - a.lat) * toR, dLng = (b.lng - a.lng) * toR;
    const la1 = a.lat * toR, la2 = b.lat * toR;
    const x = Math.sin(dLat / 2) ** 2 + Math.cos(la1) * Math.cos(la2) * Math.sin(dLng / 2) ** 2;
    return 2 * R * Math.asin(Math.min(1, Math.sqrt(x)));
  }
  function clusterPhotos(photos, radiusKm) {
    const clusters = [];
    for (const p of photos) {
      if (p.lat == null || p.lng == null) continue;
      let best = null, bestD = Infinity;
      for (const c of clusters) {
        const d = haversineKm(c, p);
        if (d < radiusKm && d < bestD) { best = c; bestD = d; }
      }
      if (best) {
        best.photos.push(p);
        best.lat = (best.lat * (best.photos.length - 1) + p.lat) / best.photos.length;
        best.lng = (best.lng * (best.photos.length - 1) + p.lng) / best.photos.length;
      } else {
        clusters.push({ id: 'c' + clusters.length, lat: p.lat, lng: p.lng, photos: [p] });
      }
    }
    for (const c of clusters) {
      const names = {};
      for (const p of c.photos) names[p.place] = (names[p.place] || 0) + 1;
      c.place = Object.keys(names).sort((a, b) => names[b] - names[a])[0];
      c.count = c.photos.length;
      c.photos.sort((a, b) => (a.taken_at || '').localeCompare(b.taken_at || ''));
    }
    return clusters;
  }

  // ── countries (derived from photos, any country in the world) ─────────────
  const _regionNames = (typeof Intl !== 'undefined' && Intl.DisplayNames)
    ? new Intl.DisplayNames(['es'], { type: 'region' })
    : null;
  // Localized (Spanish) country name from an ISO 3166-1 alpha-2 code, e.g.
  // "ES" → "España", "FR" → "Francia". Falls back to the code itself.
  function countryName(iso) {
    if (!iso) return '';
    try { return (_regionNames && _regionNames.of(iso)) || iso; }
    catch (e) { return iso; }
  }
  // Group photos into the countries they were taken in. Each entry carries the
  // ISO code, localized name, photo count and a centroid used to place its label
  // and aim the fly-in. Longitude is averaged on the circle (atan2 of summed
  // sin/cos) so countries straddling the ±180° antimeridian (Fiji, NZ, Russia,
  // US/Alaska) don't collapse to the wrong ocean; latitude never wraps.
  const _D2R = Math.PI / 180;
  function groupByCountry(photos) {
    const by = {};
    for (const p of photos) {
      if (p.lat == null || p.lng == null || !p.country_iso) continue;
      const c = by[p.country_iso] || (by[p.country_iso] = { iso: p.country_iso, sumLat: 0, sumX: 0, sumY: 0, count: 0 });
      c.sumLat += p.lat;
      c.sumX += Math.cos(p.lng * _D2R);
      c.sumY += Math.sin(p.lng * _D2R);
      c.count++;
    }
    return Object.keys(by)
      .map((iso) => {
        const c = by[iso];
        const lng = Math.atan2(c.sumY, c.sumX) / _D2R;
        return { iso, name: countryName(iso), lat: c.sumLat / c.count, lng, count: c.count };
      })
      .sort((a, b) => b.count - a.count);
  }

  // ── REST API + explicit demo dataset ───────────────────────────────────────
  const strip = (p) => { const { _seed, _pal, ...rest } = p; return rest; };

  function demoPhotos(filter) {
    let list = PHOTOS;
    if (filter.trip_id != null) list = list.filter((p) => p.trip_id === filter.trip_id);
    if (filter.country) list = list.filter((p) => p.country_iso === filter.country);
    if (filter.bbox) {
      const [minLat, minLng, maxLat, maxLng] = filter.bbox;
      list = list.filter((p) => p.lat >= minLat && p.lat <= maxLat && p.lng >= minLng && p.lng <= maxLng);
    }
    return list.map(strip);
  }

  // All API calls send the session cookie (same-origin); `credentials: 'include'`
  // also covers a separately-served dev frontend.
  const OPTS = { credentials: 'include' };

  const OrbeData = {
    BASE_URL: '',
    isDemo: DEMO_MODE,
    async fetchTrips() {
      if (DEMO_MODE) return TRIPS.map((t) => ({ ...t }));
      const resp = await fetch('/trips', OPTS);
      if (!resp.ok) throw new Error(`Failed to fetch trips: ${resp.status}`);
      return await resp.json();
    },
    async fetchPhotos(filter) {
      filter = filter || {};
      if (DEMO_MODE) return demoPhotos(filter);
      const params = new URLSearchParams();
      if (filter.trip_id != null) params.append('trip_id', filter.trip_id);
      if (filter.country) params.append('country', filter.country);
      if (filter.bbox) params.append('bbox', filter.bbox.join(','));

      const resp = await fetch(`/photos?${params.toString()}`, OPTS);
      if (!resp.ok) throw new Error(`Failed to fetch photos: ${resp.status}`);
      return await resp.json();
    },
    async patchPhoto(id, fields) {
      if (DEMO_MODE) throw new Error('Photo editing is disabled in demo mode');
      const resp = await fetch(`/photos/${id}`, {
        method: 'PATCH',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(fields),
      });
      if (!resp.ok) throw new Error(`Failed to patch photo: ${resp.status}`);
      return await resp.json();
    },

    // ── auth ──────────────────────────────────────────────────────────────────
    async status() {
      if (DEMO_MODE) {
        return { authenticated: true, user: { id: 0, username: 'demo', display_name: 'Demo' }, users: [] };
      }
      const resp = await fetch('/api/auth/status', OPTS);
      if (!resp.ok) throw new Error(`status ${resp.status}`);
      return await resp.json();
    },
    async login(body) { return this._authPost('/api/auth/login', body); },
    async setup(body) { return this._authPost('/api/auth/setup', body); },
    async _authPost(url, body) {
      const resp = await fetch(url, {
        method: 'POST', credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      const out = { ok: resp.ok, status: resp.status, user: null };
      if (resp.ok) { try { out.user = await resp.json(); } catch (e) {} }
      return out;
    },
    async logout() {
      if (DEMO_MODE) return;
      await fetch('/api/auth/logout', { method: 'POST', credentials: 'include' });
    },

    // ── drive (per-user) ───────────────────────────────────────────────────────
    async driveStatus() {
      if (DEMO_MODE) throw new Error('Google Drive is disabled in demo mode');
      const resp = await fetch('/api/drive/status', OPTS);
      if (!resp.ok) throw new Error(`drive status ${resp.status}`);
      return await resp.json();
    },
    async driveCredentials(formData) {
      if (DEMO_MODE) throw new Error('Google Drive is disabled in demo mode');
      const resp = await fetch('/api/drive/credentials', { method: 'POST', credentials: 'include', body: formData });
      return { ok: resp.ok, status: resp.status };
    },
    async driveDisconnect() {
      if (DEMO_MODE) return;
      await fetch('/api/drive/disconnect', { method: 'POST', credentials: 'include' });
    },

    // ── live updates (SSE) — started after authentication ──────────────────────
    startEvents() {
      if (DEMO_MODE || this._sseStarted || typeof window === 'undefined' || typeof window.EventSource === 'undefined') return;
      this._sseStarted = true;
      const es = new EventSource('/events', { withCredentials: true });
      es.onmessage = (e) => {
        try {
          const data = JSON.parse(e.data);
          if (data && data.type === 'photo_added') {
            window.dispatchEvent(new CustomEvent('orbe-photo-added', { detail: data.photo }));
          }
        } catch (err) { console.error('Failed to parse SSE event:', err); }
      };
      es.onerror = (e) => {
        if (window.location.protocol !== 'file:') console.warn('SSE connection error, will retry...', e);
      };
    },
    // helpers used by the UI (not part of the REST surface)
    _raw: PHOTOS,
    clusterPhotos,
    haversineKm,
    countryName,
    groupByCountry,
    resolvePhotoImage(photoLike, size) {
      // Prefer real backend URLs. `orbe://` identifies demo placeholders and
      // must be resolved to a generated image below instead of sent to the browser.
      const candidate = size === 'thumb' ? photoLike.url_thumb
        : size === 'full' ? photoLike.url_full : photoLike.url_medium;
      if (candidate && !candidate.startsWith('orbe://')) return candidate;

      // Fallback to procedurally generated mock images
      const full = PHOTO_BY_ID.get(photoLike.id) || photoLike;
      if (full && full._seed) {
        return resolvePhotoImage(full, size);
      }
      return photoLike.url_medium || photoLike.url_thumb || photoLike.url_full || '';
    },
    blurhashToCanvas,
    blurhashToURL(hash, w, h, punch) { return blurhashToCanvas(hash, w || 32, h || 24, punch).toDataURL(); },
  };

  // SSE is started by OrbeData.startEvents() once the user is authenticated
  // (see orbe-auth.js), so the stream carries the session cookie and we don't
  // hit /events before login.

  window.OrbeData = OrbeData;
})();
