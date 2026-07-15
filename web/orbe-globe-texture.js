/* orbe-globe-texture.js — builds the equirectangular Earth texture + Spain glow
 * map from GeoJSON. Stylised, not photographic: deep ocean with depth, land
 * shaded by biome + procedural relief, visited country (Spain) in amber.
 *
 * window.OrbeTexture.build(featuresGeoJSON, style) -> {
 *   map:   <canvas> 4096x2048  (diffuse / color)
 *   glow:  <canvas> 2048x1024  (emissive — amber where visited, black else)
 *   rough: <canvas> 2048x1024  (roughness — glossy ocean, matte land → sun glint)
 * }
 */
(function () {
  'use strict';

  let W = 8192, H = 4096;

  function proj(lng, lat) {
    return [((lng + 180) / 360) * W, ((90 - lat) / 180) * H];
  }

  // Seamless relief field rendered at a FIXED resolution (cheap regardless of
  // the final map size) — callers scale it up. Soft radial blobs, no grid →
  // no banding.
  const NW = 3072, NH = 1536;
  function fractalNoise(seed) {
    const c = document.createElement('canvas'); c.width = NW; c.height = NH;
    const ctx = c.getContext('2d');
    ctx.fillStyle = '#808080'; ctx.fillRect(0, 0, NW, NH);
    let s = seed >>> 0;
    const rnd = () => { s = (s * 1664525 + 1013904223) >>> 0; return s / 4294967296; };
    const scales = [
      { n: Math.round((NW * NH) / (150 * 150)), rmin: 0.06, rmax: 0.14, amax: 0.12 },
      { n: Math.round((NW * NH) / (52 * 52)), rmin: 0.015, rmax: 0.05, amax: 0.10 },
    ];
    for (const sc of scales) {
      for (let i = 0; i < sc.n; i++) {
        const cx = rnd() * NW, cy = rnd() * NH;
        const r = (sc.rmin + rnd() * (sc.rmax - sc.rmin)) * NW;
        const v = rnd() > 0.5 ? 255 : 0;
        const a = 0.03 + rnd() * sc.amax;
        const g = ctx.createRadialGradient(cx, cy, 0, cx, cy, r);
        g.addColorStop(0, `rgba(${v},${v},${v},${a})`);
        g.addColorStop(1, `rgba(${v},${v},${v},0)`);
        ctx.fillStyle = g; ctx.beginPath(); ctx.arc(cx, cy, r, 0, 7); ctx.fill();
      }
    }
    return c;
  }

  // land mask at an arbitrary (smaller) resolution, for halftone / speckle sampling
  function maskData(landPath, mw, mh) {
    const c = document.createElement('canvas'); c.width = mw; c.height = mh;
    const x = c.getContext('2d');
    x.fillStyle = '#000'; x.fillRect(0, 0, mw, mh);
    x.save(); x.scale(mw / W, mh / H); x.fillStyle = '#fff'; x.fill(landPath); x.restore();
    return x.getImageData(0, 0, mw, mh).data;
  }

  // add all rings of a feature to a Path2D in pixel space.
  // Breaks the subpath on antimeridian crossings (a ring jumping +179°→-179°
  // would otherwise draw a horizontal line across the whole map).
  function featurePath(feature, path) {
    const g = feature.geometry; if (!g) return;
    const polys = g.type === 'Polygon' ? [g.coordinates] : g.type === 'MultiPolygon' ? g.coordinates : [];
    for (const poly of polys) {
      for (const ring of poly) {
        let prevX = null, started = false;
        for (let i = 0; i < ring.length; i++) {
          const [x, y] = proj(ring[i][0], ring[i][1]);
          if (!started || (prevX !== null && Math.abs(x - prevX) > W * 0.5)) {
            path.moveTo(x, y); started = true;
          } else path.lineTo(x, y);
          prevX = x;
        }
        path.closePath();
      }
    }
  }

  // vertical biome gradient (by latitude) painted full width
  function biomeGradient(ctx, style) {
    const g = ctx.createLinearGradient(0, 0, 0, H);
    const stops = style.land === 'mono'
      ? [[0, '#33414e'], [0.5, '#3c4a55'], [1, '#33414e']]
      : style.land === 'atlas'
      ? [[0, '#3a4456'], [0.2, '#46503f'], [0.5, '#55502f'], [0.78, '#414d3c'], [1, '#3a4456']]
      : // topographic biomes pole→equator→pole
        [[0.0, '#d9e4ec'], [0.08, '#9fb0ad'], [0.18, '#6f7e5c'], [0.30, '#5e6e3f'],
         [0.42, '#7b7d44'], [0.5, '#5f7138'], [0.58, '#7b7d44'], [0.70, '#5e6e3f'],
         [0.82, '#6f7e5c'], [0.92, '#9fb0ad'], [1.0, '#d9e4ec']];
    for (const [p, c] of stops) g.addColorStop(p, c);
    ctx.fillStyle = g; ctx.fillRect(0, 0, W, H);
  }

  function build(features, style) {
    style = style || {};
    W = style.size || 8192; H = W / 2;
    const accent = style.accent || '#f4a259';
    const map = document.createElement('canvas'); map.width = W; map.height = H;
    const ctx = map.getContext('2d');
    // A canvas this big can fail to allocate (esp. right after a reload).
    // Throw so the caller can retry at a smaller size instead of silently
    // returning a blank texture.
    if (!ctx) throw new Error('canvas 2d context unavailable at ' + W);

    // ── ocean ────────────────────────────────────────────────────────────────
    const og = ctx.createLinearGradient(0, 0, 0, H);
    // monotonic luminance pole→pole (no mid peak → no Mach-band line at equator)
    og.addColorStop(0.0, '#123247');
    og.addColorStop(0.5, '#0a2433');
    og.addColorStop(1.0, '#050f18');
    ctx.fillStyle = og; ctx.fillRect(0, 0, W, H);
    // faint ocean texture
    ctx.globalAlpha = 0.06; ctx.globalCompositeOperation = 'overlay';
    ctx.drawImage(fractalNoise(99), 0, 0, W, H);
    ctx.globalAlpha = 1; ctx.globalCompositeOperation = 'source-over';

    // ── land mask ──────────────────────────────────────────────────────────
    // visitedIds: world-atlas feature ids to paint amber (the visited
    // countries). Empty until the UI reports which countries have photos.
    const visited = style.visitedIds || new Set();
    const landPath = new Path2D();
    const visitedPath = new Path2D();
    for (const f of features) {
      featurePath(f, landPath);
      if (visited.has(String(f.id))) featurePath(f, visitedPath);
    }

    // coastal shelf: stacked soft strokes around land read as shallow water
    ctx.strokeStyle = 'rgba(96,170,200,0.05)'; ctx.lineWidth = W * 0.006; ctx.stroke(landPath);
    ctx.strokeStyle = 'rgba(96,170,200,0.07)'; ctx.lineWidth = W * 0.003; ctx.stroke(landPath);
    ctx.strokeStyle = 'rgba(110,185,210,0.10)'; ctx.lineWidth = W * 0.0013; ctx.stroke(landPath);

    // land color layer (biome gradient + relief), clipped to land mask
    const land = document.createElement('canvas'); land.width = W; land.height = H;
    const lctx = land.getContext('2d');
    if (!lctx) throw new Error('canvas 2d context unavailable at ' + W);
    biomeGradient(lctx, style);
    // relief shading
    lctx.globalAlpha = style.land === 'mono' ? 0.16 : 0.5;
    lctx.globalCompositeOperation = 'overlay';
    lctx.drawImage(fractalNoise(7), 0, 0, W, H);
    lctx.globalAlpha = style.land === 'mono' ? 0.1 : 0.22;
    lctx.drawImage(fractalNoise(1337), 0, 0, W, H);
    lctx.globalAlpha = 1; lctx.globalCompositeOperation = 'destination-in';
    lctx.fill(landPath);
    lctx.globalCompositeOperation = 'source-over';

    if (style.land === 'dotted') {
      // halftone: sample a small land mask, draw glowing dots on the full map
      const MW = 2048, MH = 1024, md = maskData(landPath, MW, MH);
      const sx = W / MW, sy = H / MH, step = 6, r = step * sx * 0.34;
      ctx.fillStyle = '#3f7d86';
      for (let y = step; y < MH; y += step) {
        for (let x = step; x < MW; x += step) {
          if (md[(y * MW + x) * 4] > 120) {
            ctx.beginPath(); ctx.arc(x * sx, y * sy, r, 0, 7); ctx.fill();
          }
        }
      }
    } else {
      ctx.drawImage(land, 0, 0);
    }

    // atlas city-light speckles
    if (style.land === 'atlas') {
      const MW = 2048, MH = 1024, md = maskData(landPath, MW, MH);
      const sx = W / MW, sy = H / MH;
      ctx.globalCompositeOperation = 'lighter';
      let s = 5;
      for (let i = 0; i < 16000; i++) {
        s = (s * 1103515245 + 12345) & 0x7fffffff; const mx = (s / 0x7fffffff) * MW | 0;
        s = (s * 1103515245 + 12345) & 0x7fffffff; const my = (s / 0x7fffffff) * MH | 0;
        if (md[(my * MW + mx) * 4] > 120) {
          ctx.fillStyle = 'rgba(255,200,120,0.5)';
          ctx.beginPath(); ctx.arc(mx * sx, my * sy, 2.6, 0, 7); ctx.fill();
        }
      }
      ctx.globalCompositeOperation = 'source-over';
    }

    // coastline / borders
    ctx.lineWidth = 1.7; ctx.strokeStyle = 'rgba(180,210,220,0.18)';
    ctx.stroke(landPath);

    // ── visited country: amber ────────────────────────────────────────────
    ctx.save();
    ctx.clip(visitedPath);
    const ag = ctx.createLinearGradient(0, 0, 0, H);
    ag.addColorStop(0, shade(accent, 0.25)); ag.addColorStop(1, shade(accent, -0.25));
    ctx.fillStyle = ag; ctx.fillRect(0, 0, W, H);
    ctx.globalAlpha = 0.4; ctx.globalCompositeOperation = 'overlay';
    ctx.drawImage(fractalNoise(51), 0, 0, W, H);
    ctx.restore();
    ctx.globalAlpha = 1; ctx.globalCompositeOperation = 'source-over';
    ctx.lineWidth = 3.4; ctx.strokeStyle = shade(accent, 0.4); ctx.stroke(visitedPath);

    // ── glow (emissive) map ────────────────────────────────────────────────
    const GW = 4096, GH = 2048;
    const glow = document.createElement('canvas'); glow.width = GW; glow.height = GH;
    const gctx = glow.getContext('2d');
    gctx.fillStyle = '#000'; gctx.fillRect(0, 0, GW, GH);
    gctx.save(); gctx.scale(GW / W, GH / H);
    gctx.filter = 'blur(12px)';
    gctx.fillStyle = shade(accent, 0.15); gctx.fill(visitedPath);
    gctx.filter = 'none';
    gctx.fillStyle = shade(accent, 0.45); gctx.fill(visitedPath);
    gctx.restore();

    // ── roughness map ──────────────────────────────────────────────────────
    // glossy ocean + matte land: the key light leaves a soft sun glint on the
    // sea that travels as the globe turns.
    const RW = 2048, RH = 1024;
    const rough = document.createElement('canvas'); rough.width = RW; rough.height = RH;
    const rctx = rough.getContext('2d');
    rctx.fillStyle = '#5a6470'; rctx.fillRect(0, 0, RW, RH);
    rctx.save(); rctx.scale(RW / W, RH / H);
    rctx.fillStyle = '#ececec'; rctx.fill(landPath);
    rctx.restore();

    return { map, glow, rough };
  }

  function shade(hex, f) {
    const n = parseInt(hex.slice(1), 16);
    let r = (n >> 16) & 255, g = (n >> 8) & 255, b = n & 255;
    if (f < 0) { r *= 1 + f; g *= 1 + f; b *= 1 + f; }
    else { r += (255 - r) * f; g += (255 - g) * f; b += (255 - b) * f; }
    return `rgb(${r | 0},${g | 0},${b | 0})`;
  }

  window.OrbeTexture = { build, proj };
})();
