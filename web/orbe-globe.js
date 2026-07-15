/* orbe-globe.js — the 3D globe engine (three.js).
 * Exposes window.OrbeGlobe.init(canvas, opts) -> engine.
 *
 * Phases:  'loading' → 'intro' (scroll-driven spin+zoom) → 'globe' (free drag
 * with inertia) → 'country' (flown into Spain, photo dots visible).
 */
(function () {
  'use strict';
  const T = window.THREE;
  const RAD = Math.PI / 180;
  const easeInOut = (t) => (t < 0.5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2);
  const clamp01 = (t) => Math.max(0, Math.min(1, t));

  function latLngToVec3(lat, lng, r) {
    const phi = (90 - lat) * RAD, theta = (lng + 180) * RAD;
    return new T.Vector3(
      -r * Math.cos(theta) * Math.sin(phi),
      r * Math.cos(phi),
      r * Math.sin(theta) * Math.sin(phi)
    );
  }
  function vec3ToLatLng(v) {
    const r = v.length();
    const lat = 90 - Math.acos(v.y / r) / RAD;
    let lng = Math.atan2(v.z, -v.x) / RAD - 180;
    while (lng < -180) lng += 360; while (lng > 180) lng -= 360;
    return { lat, lng };
  }

  const DIST = { space: 4.7, intro: 2.55, globe: 2.8, country: 1.72 };

  // Photo-dot sizing model. A dot is rendered as a fraction of the country's
  // *apparent* size (so big countries get bigger dots, small ones smaller —
  // the dot stays a constant fraction of what you see), then clamped to a
  // comfortable on-screen pixel range that differs for touch vs mouse: a phone
  // needs a bigger tap target, a desktop wants something small and precise.
  // The clamp is also what keeps micro-countries clickable and huge ones sane.
  // All values are tunable; nothing here is load-bearing for correctness.
  const DOT = {
    fracMouse: 0.05, fracTouch: 0.115,  // dot footprint ÷ country apparent diameter
    minPxMouse: 12, maxPxMouse: 30,      // dot footprint clamp (CSS px), mouse — small & jewel-like
    minPxTouch: 44, maxPxTouch: 80,     // dot footprint clamp (CSS px), touch — comfortable tap target
    hitMinPxMouse: 22, hitMinPxTouch: 48, // min tap-target diameter (CSS px)
    coreRatio: 0.22, ringRatio: 0.36,   // bright core / ring size ÷ dot footprint (heavier at small sizes)
    radiusPctl: 0.82,  // percentile of border-vertex angular distance = country "radius"
                       // (a percentile, not the max, so far-flung territories such as
                       //  the Canary Islands or Alaska don't inflate the size)
    defaultRho: 0.09,  // fallback country angular radius (rad) when no feature matched
  };
  function isTouchDevice() {
    return window.matchMedia && window.matchMedia('(pointer: coarse)').matches;
  }

  function init(canvas, opts) {
    opts = opts || {};
    const emitter = {};
    const on = (ev, cb) => { (emitter[ev] = emitter[ev] || []).push(cb); };
    const fire = (ev, d) => { (emitter[ev] || []).forEach((cb) => cb(d)); };

    // ── renderer / scene / camera ────────────────────────────────────────────
    const renderer = new T.WebGLRenderer({ canvas, antialias: true, alpha: false });
    renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2));
    renderer.setClearColor(0x04060d, 1);
    const scene = new T.Scene();
    const camera = new T.PerspectiveCamera(42, 1, 0.01, 100);
    camera.position.set(0, 0, DIST.space);

    const sceneRoot = new T.Group(); scene.add(sceneRoot);
    const globeGroup = new T.Group(); sceneRoot.add(globeGroup);

    // ── lighting ─────────────────────────────────────────────────────────────
    scene.add(new T.AmbientLight(0x5a6b86, 1.05));
    const key = new T.DirectionalLight(0xfff0e0, 1.15); key.position.set(2, 1.1, 2.5); scene.add(key);
    const rim = new T.DirectionalLight(0x3b6ea5, 0.7); rim.position.set(-2.5, -0.5, -1); scene.add(rim);

    // ── starfield ────────────────────────────────────────────────────────────
    let stars = buildStars();
    scene.add(stars);
    function buildStars() {
      // ~45% of the stars are squeezed towards a tilted great circle → a faint
      // milky-way band; per-star colour (cool white / warm / pale teal).
      const N = 3400, pos = new Float32Array(N * 3), siz = new Float32Array(N),
        pha = new Float32Array(N), col = new Float32Array(N * 3);
      const band = new T.Vector3(0.35, 1, 0.22).normalize(); // band plane normal
      const p = new T.Vector3();
      for (let i = 0; i < N; i++) {
        const u = Math.random(), v = Math.random();
        const th = 2 * Math.PI * u, ph = Math.acos(2 * v - 1);
        p.set(Math.sin(ph) * Math.cos(th), Math.sin(ph) * Math.sin(th), Math.cos(ph));
        const inBand = Math.random() < 0.45;
        if (inBand) p.addScaledVector(band, -p.dot(band) * 0.85).normalize();
        const r = 40 + Math.random() * 30;
        pos[i * 3] = p.x * r; pos[i * 3 + 1] = p.y * r; pos[i * 3 + 2] = p.z * r;
        siz[i] = (Math.random() * 2.4 + 0.5) * (inBand ? 0.8 : 1);
        pha[i] = Math.random() * 6.28;
        const t = Math.random();
        if (t < 0.68) { col[i * 3] = 0.82; col[i * 3 + 1] = 0.88; col[i * 3 + 2] = 1.0; }       // cool white
        else if (t < 0.9) { col[i * 3] = 1.0; col[i * 3 + 1] = 0.86; col[i * 3 + 2] = 0.68; }   // warm
        else { col[i * 3] = 0.72; col[i * 3 + 1] = 0.95; col[i * 3 + 2] = 0.95; }               // pale teal
      }
      const g = new T.BufferGeometry();
      g.setAttribute('position', new T.BufferAttribute(pos, 3));
      g.setAttribute('aSize', new T.BufferAttribute(siz, 1));
      g.setAttribute('aPhase', new T.BufferAttribute(pha, 1));
      g.setAttribute('aColor', new T.BufferAttribute(col, 3));
      const m = new T.ShaderMaterial({
        uniforms: { uTime: { value: 0 }, uPix: { value: renderer.getPixelRatio() } },
        transparent: true, depthWrite: false, blending: T.AdditiveBlending,
        vertexShader: `attribute float aSize; attribute float aPhase; attribute vec3 aColor;
          uniform float uTime; uniform float uPix;
          varying float vT; varying vec3 vC;
          void main(){ vT = 0.6 + 0.4*sin(uTime*1.5 + aPhase); vC = aColor;
            vec4 mv = modelViewMatrix * vec4(position,1.0);
            gl_PointSize = aSize * uPix * (60.0 / -mv.z);
            gl_Position = projectionMatrix * mv; }`,
        fragmentShader: `varying float vT; varying vec3 vC;
          void main(){ vec2 c = gl_PointCoord - 0.5; float d = length(c);
            float a = smoothstep(0.5,0.0,d) * vT;
            gl_FragColor = vec4(vC, a); }`,
      });
      return new T.Points(g, m);
    }

    // ── shooting stars ───────────────────────────────────────────────────────
    // A tiny pool of additive streaks crossing the star shell every few
    // seconds. Spawned inside the camera frustum so they're usually visible;
    // the opaque globe depth-occludes any that pass behind it.
    const meteorTex = (() => {
      const c = document.createElement('canvas'); c.width = 128; c.height = 16;
      const x = c.getContext('2d');
      const lg = x.createLinearGradient(0, 0, 128, 0);
      lg.addColorStop(0, 'rgba(255,255,255,0)'); lg.addColorStop(0.75, 'rgba(255,255,255,0.9)');
      lg.addColorStop(0.92, 'rgba(255,255,255,1)'); lg.addColorStop(1, 'rgba(255,255,255,0)');
      x.fillStyle = lg; x.fillRect(0, 0, 128, 16);
      x.globalCompositeOperation = 'destination-in';
      const vg = x.createLinearGradient(0, 0, 0, 16);
      vg.addColorStop(0, 'rgba(0,0,0,0)'); vg.addColorStop(0.5, 'rgba(0,0,0,1)'); vg.addColorStop(1, 'rgba(0,0,0,0)');
      x.fillStyle = vg; x.fillRect(0, 0, 128, 16);
      return new T.CanvasTexture(c);
    })();
    const meteors = [];
    for (let i = 0; i < 3; i++) {
      const mesh = new T.Mesh(
        new T.PlaneGeometry(1, 1),
        new T.MeshBasicMaterial({
          map: meteorTex, transparent: true, blending: T.AdditiveBlending,
          depthWrite: false, side: T.DoubleSide, opacity: 0,
        })
      );
      mesh.visible = false; scene.add(mesh);
      meteors.push({ mesh, vel: new T.Vector3(), t: 0, dur: 1, active: false });
    }
    let nextMeteor = 4 + Math.random() * 6;
    const _m4 = new T.Matrix4(), _mx = new T.Vector3(), _my = new T.Vector3(), _mz = new T.Vector3();
    function spawnMeteor(m) {
      const pos = new T.Vector3(Math.random() * 1.6 - 0.8, Math.random() * 1.2 - 0.2, 0.5)
        .unproject(camera).normalize().multiplyScalar(46);
      const a = (200 + Math.random() * 140) * RAD; // mostly downward diagonals
      m.vel.set(Math.cos(a), Math.sin(a), 0).applyQuaternion(camera.quaternion)
        .multiplyScalar(16 + Math.random() * 14);
      m.t = 0; m.dur = 0.9 + Math.random() * 0.7; m.active = true;
      m.mesh.position.copy(pos);
      const len = m.vel.length() * 0.22;
      m.mesh.scale.set(len, len * 0.045, 1);
      _mz.copy(camera.position).sub(pos).normalize();
      _mx.copy(m.vel).normalize();
      _my.crossVectors(_mz, _mx).normalize();
      _mz.crossVectors(_mx, _my);
      _m4.makeBasis(_mx, _my, _mz);
      m.mesh.quaternion.setFromRotationMatrix(_m4);
      m.mesh.visible = true;
    }
    function updateMeteors(dt) {
      if (!tweaks.stars) {
        for (const m of meteors) { m.active = false; m.mesh.visible = false; }
        return;
      }
      nextMeteor -= dt;
      if (nextMeteor <= 0) {
        const free = meteors.find((m) => !m.active);
        if (free) spawnMeteor(free);
        nextMeteor = 5 + Math.random() * 9;
      }
      for (const m of meteors) {
        if (!m.active) continue;
        m.t += dt;
        const k = m.t / m.dur;
        if (k >= 1) { m.active = false; m.mesh.visible = false; continue; }
        m.mesh.position.addScaledVector(m.vel, dt);
        m.mesh.material.opacity = Math.sin(Math.PI * k) * 0.9;
      }
    }

    // ── globe mesh + atmosphere (textures filled after geo loads) ────────────
    // roughness 1.0 so the per-pixel roughnessMap governs entirely (glossy
    // ocean → travelling sun glint, matte land). Starts dark-ocean colored:
    // until the texture is built the lit white material + white emissive would
    // otherwise render a glowing white ball (visible e.g. behind the login).
    const globeMat = new T.MeshStandardMaterial({
      color: 0x0d2233, roughness: 1.0, metalness: 0.0,
      emissive: 0xffffff, emissiveIntensity: 0.0,
    });
    const globe = new T.Mesh(new T.SphereGeometry(1, 160, 160), globeMat);
    globeGroup.add(globe);

    // atmosphere shell (fresnel, additive, backside)
    const atmoUniforms = {
      uColor: { value: new T.Color(0x5fb6e6) },
      uColor2: { value: new T.Color(0xf4a259) },
      uPower: { value: 3.0 }, uIntensity: { value: 1.0 },
    };
    const atmo = new T.Mesh(new T.SphereGeometry(1, 64, 64), new T.ShaderMaterial({
      uniforms: atmoUniforms, transparent: true, side: T.BackSide,
      blending: T.AdditiveBlending, depthWrite: false,
      vertexShader: `varying vec3 vN; varying vec3 vP;
        void main(){ vN = normalize(normalMatrix*normal);
          vec4 mv = modelViewMatrix*vec4(position,1.0); vP = mv.xyz;
          gl_Position = projectionMatrix*mv; }`,
      fragmentShader: `varying vec3 vN; varying vec3 vP; uniform vec3 uColor; uniform vec3 uColor2;
        uniform float uPower; uniform float uIntensity;
        void main(){ vec3 vd = normalize(-vP);
          float f = pow(1.0 - abs(dot(vN, vd)), uPower);
          vec3 col = mix(uColor, uColor2, smoothstep(0.3,1.0,f)*0.5);
          gl_FragColor = vec4(col, f*uIntensity); }`,
    }));
    atmo.scale.setScalar(1.16); sceneRoot.add(atmo);

    // ── cloud veil ───────────────────────────────────────────────────────────
    // A thin procedural cloud shell attached to the globe (drags with it) with
    // its own slow drift. Lit by the scene lights so the day side glows; fades
    // way down in country phase so it never muddies the photo dots.
    function buildCloudTexture() {
      const CW = 1024, CH = 512;
      const c = document.createElement('canvas'); c.width = CW; c.height = CH;
      const x = c.getContext('2d');
      x.fillStyle = '#000'; x.fillRect(0, 0, CW, CH);
      let s = 20260611;
      const rnd = () => { s = (s * 1664525 + 1013904223) >>> 0; return s / 4294967296; };
      for (let i = 0; i < 2600; i++) {
        const px = rnd() * CW, py = rnd() * CH;
        const lat = Math.abs(py / CH - 0.5) * 2;                      // 0 equator → 1 pole
        const bandW = 0.35 + 0.65 * Math.abs(Math.sin((py / CH) * Math.PI * 3.2 + 0.7));
        if (rnd() > bandW * (1 - Math.pow(lat, 3))) continue;         // banded, thin at poles
        const r = 4 + rnd() * 26, a = 0.03 + rnd() * 0.10;
        // blob stretched along longitude; drawn at x±CW too so the seam tiles
        for (const ox of [0, -CW, CW]) {
          x.save(); x.translate(px + ox, py); x.scale(2.3, 1);
          const g = x.createRadialGradient(0, 0, 0, 0, 0, r);
          g.addColorStop(0, `rgba(255,255,255,${a})`);
          g.addColorStop(1, 'rgba(255,255,255,0)');
          x.fillStyle = g; x.beginPath(); x.arc(0, 0, r, 0, 7); x.fill(); x.restore();
        }
      }
      return new T.CanvasTexture(c);
    }
    const cloudMat = new T.MeshStandardMaterial({
      color: 0xffffff, alphaMap: buildCloudTexture(), transparent: true,
      depthWrite: false, roughness: 1, metalness: 0, opacity: 0,
    });
    const clouds = new T.Mesh(new T.SphereGeometry(1.022, 64, 64), cloudMat);
    clouds.renderOrder = 1;
    globeGroup.add(clouds);

    // ── markers + arcs containers ────────────────────────────────────────────
    const markerGroup = new T.Group(); globeGroup.add(markerGroup);
    const arcGroup = new T.Group(); globeGroup.add(arcGroup);
    let markers = [];   // {mesh(core), hit, sprite, ring, cluster, coreBase, hitBase, spriteBase, ringBase, appear}
    let arcs = [];      // {mesh, mat}
    let currentCountryIso = null;      // country currently flown into (drives dot sizing)
    let markerCtx = null;              // {iso, lat, lng} kept so resize can rescale dots
    const raycaster = new T.Raycaster();

    // soft round sprite texture for dots
    const dotTex = (() => {
      const c = document.createElement('canvas'); c.width = c.height = 64;
      const x = c.getContext('2d'); const g = x.createRadialGradient(32, 32, 0, 32, 32, 32);
      g.addColorStop(0, 'rgba(255,255,255,1)'); g.addColorStop(0.4, 'rgba(255,255,255,0.6)');
      g.addColorStop(1, 'rgba(255,255,255,0)'); x.fillStyle = g; x.fillRect(0, 0, 64, 64);
      const t = new T.CanvasTexture(c); return t;
    })();

    // ── state ────────────────────────────────────────────────────────────────
    let phase = 'loading';
    let accent = new T.Color(opts.accent || '#f4a259');
    let introP = 0;
    let curDist = DIST.space;
    const orient = new T.Quaternion();    // globe orientation
    let spin = 0;                          // idle auto-spin angle accumulator
    let autoRotate = true;
    let dragging = false, hasDragged = false;
    let vYaw = 0, vPitch = 0;              // inertia
    let fly = null;                        // active camera/orient tween
    let pulse = 0;
    let arcReveal = 0, arcTarget = 0;
    let hovered = null;
    let visitedGlow = 0;                   // emissive pulse base
    const tweaks = { land: 'topographic', stars: true, arcs: true, clouds: true, atmo: 1.0, rotate: 1.0, accent: opts.accent || '#f4a259' };

    function setPhase(p) { if (p !== phase) { phase = p; fire('phase', p); } }

    // ── geo + texture ────────────────────────────────────────────────────────
    // visited-country state (populated by setVisited from the photo set; no
    // country is ever hard-coded).
    let visitedIds = new Set();   // world-atlas feature ids painted amber
    let visitedFeatures = [];     // [{feature, iso}] for click/hover hit-test
    let featureByIso = {};        // iso → {feature, iso} for country-size lookup
    const warnedNoFeature = new Set(); // isos already warned about (dedupe console noise)
    let countriesByIso = {};      // iso → {iso, lat, lng, count}
    let pendingVisited = null;    // photos awaiting geo load
    function buildTexture() {
      const maxTex = renderer.capabilities.maxTextureSize || 4096;
      let size = Math.min(8192, maxTex);
      let built = null;
      // A canvas this large can fail to allocate under memory pressure (typical
      // right after a reload, before the old page's canvases are reclaimed).
      // Halve the resolution and retry rather than leaving the globe bare.
      for (;;) {
        try {
          built = window.OrbeTexture.build(window.__ORBE_FEATURES || [], {
            accent: tweaks.accent, land: tweaks.land, size, visitedIds,
          });
          break;
        } catch (e) {
          if (size <= 2048) throw e;
          size = size / 2;
          console.warn('orbe: texture build failed, retrying at', size, e);
        }
      }
      const mapTex = new T.CanvasTexture(built.map);
      mapTex.colorSpace = T.SRGBColorSpace; mapTex.anisotropy = renderer.capabilities.getMaxAnisotropy();
      const glowTex = new T.CanvasTexture(built.glow);
      glowTex.colorSpace = T.SRGBColorSpace;
      const roughTex = new T.CanvasTexture(built.rough);
      if (globeMat.map) globeMat.map.dispose();
      if (globeMat.emissiveMap) globeMat.emissiveMap.dispose();
      if (globeMat.roughnessMap) globeMat.roughnessMap.dispose();
      globeMat.map = mapTex; globeMat.emissiveMap = glowTex;
      globeMat.roughnessMap = roughTex;
      globeMat.color.set(0xffffff); // texture carries the color from here on
      globeMat.needsUpdate = true;
    }

    async function fetchGeo(url, timeoutMs) {
      const ctl = new AbortController();
      const timer = setTimeout(() => ctl.abort(), timeoutMs);
      try {
        const res = await fetch(url, { signal: ctl.signal });
        if (!res.ok) throw new Error('http ' + res.status);
        const topo = await res.json();
        return window.topojson.feature(topo, topo.objects.countries).features;
      } finally { clearTimeout(timer); }
    }
    async function loadGeo() {
      // CDN sources first for the 50m detail, then the embedded copy so the
      // globe never depends on a CDN (or any network) to show continents.
      const urls = [
        'https://unpkg.com/world-atlas@2/countries-50m.json',
        'vendor/countries-110m.json',
      ];
      try {
        if (!window.__ORBE_FEATURES) {
          for (const u of urls) {
            try {
              const f = await fetchGeo(u, 9000);
              if (f && f.length) { window.__ORBE_FEATURES = f; break; }
            } catch (e) { /* try next source */ }
          }
          if (!window.__ORBE_FEATURES) console.warn('orbe: no geo source available, globe will show ocean only');
        }
      } catch (e) {
        console.warn('geo load failed, globe will show ocean only', e);
      }
      window.__ORBE_FEATURES = window.__ORBE_FEATURES || [];
      // If the UI reported visited countries before geo finished loading, match
      // them to features now (applyVisitedFeatures rebuilds the texture itself).
      try {
        if (pendingVisited) {
          applyVisitedFeatures(pendingVisited.photos, pendingVisited.countries);
          pendingVisited = null;
        } else {
          buildTexture();
        }
      } catch (e) {
        console.error('orbe: texture build failed, globe stays untextured', e);
      }
      // The app must come up even if something above failed — never leave the
      // page stuck on the loading screen.
      setPhase('intro');
      fire('ready');
    }

    // ── visited countries: feature matching by photo containment ──────────────
    // No country id is hard-coded. Each photo carries its country_iso (from the
    // backend geocoder); a world-atlas feature counts as "visited" when a photo
    // falls inside it, and we tag that feature with the photo's iso.
    function featureBounds(f) {
      if (f._bounds) return f._bounds;
      let minLng = Infinity, minLat = Infinity, maxLng = -Infinity, maxLat = -Infinity;
      const g = f.geometry;
      if (g) {
        const polys = g.type === 'Polygon' ? [g.coordinates] : g.type === 'MultiPolygon' ? g.coordinates : [];
        for (const poly of polys) for (const ring of poly) for (const pt of ring) {
          if (pt[0] < minLng) minLng = pt[0];
          if (pt[0] > maxLng) maxLng = pt[0];
          if (pt[1] < minLat) minLat = pt[1];
          if (pt[1] > maxLat) maxLat = pt[1];
        }
      }
      return (f._bounds = [minLng, minLat, maxLng, maxLat]);
    }
    function featureContains(f, lat, lng) {
      const b = featureBounds(f);
      if (lng < b[0] || lng > b[2] || lat < b[1] || lat > b[3]) return false;
      const g = f.geometry; if (!g) return false;
      const polys = g.type === 'Polygon' ? [g.coordinates] : g.type === 'MultiPolygon' ? g.coordinates : [];
      for (const poly of polys) {
        if (ringContains(poly[0], lng, lat)) {
          let inHole = false;
          for (let h = 1; h < poly.length; h++) if (ringContains(poly[h], lng, lat)) inHole = true;
          if (!inHole) return true;
        }
      }
      return false;
    }
    // first world-atlas feature (any country) containing the point
    function featureAt(lat, lng) {
      for (const f of (window.__ORBE_FEATURES || [])) if (featureContains(f, lat, lng)) return f;
      return null;
    }
    // iso of the visited country containing the point, or null
    function countryAt(lat, lng) {
      for (const v of visitedFeatures) if (featureContains(v.feature, lat, lng)) return v.iso;
      return null;
    }
    function sameSet(a, b) {
      if (a.size !== b.size) return false;
      for (const v of a) if (!b.has(v)) return false;
      return true;
    }
    // match photos to world-atlas features → amber highlight + hit-test set.
    // One world-atlas feature == one country (territories are merged into a
    // single MultiPolygon id), so we resolve at most once per iso — cheap — and
    // fall back to the country centroid when a country's photos all land just
    // off the coarse 50m coastline.
    function applyVisitedFeatures(photos, countries) {
      const newFeatures = [];
      const newIds = new Set();
      const resolved = new Set();
      const tag = (f, iso) => {
        resolved.add(iso);
        const id = String(f.id);
        if (newIds.has(id)) return;
        newIds.add(id);
        newFeatures.push({ feature: f, iso });
      };
      for (const p of photos || []) {
        if (p.lat == null || p.lng == null || !p.country_iso || resolved.has(p.country_iso)) continue;
        const f = featureAt(p.lat, p.lng);
        if (f) tag(f, p.country_iso);
      }
      for (const c of countries || []) {
        if (resolved.has(c.iso)) continue;
        const f = featureAt(c.lat, c.lng);
        if (f) tag(f, c.iso);
      }
      visitedFeatures = newFeatures;
      featureByIso = {};
      for (const nf of newFeatures) featureByIso[nf.iso] = nf;
      // Skip the expensive full-texture rebuild when the highlighted set is
      // unchanged (warm reload, or an SSE refresh that adds no new country).
      const changed = !sameSet(newIds, visitedIds);
      visitedIds = newIds;
      if (changed) buildTexture();
    }
    // public: report the photos + their country list (from OrbeData.groupByCountry)
    // so the globe can highlight visited countries and route the fly-in.
    function setVisited(photos, countries) {
      countriesByIso = {};
      for (const c of (countries || [])) countriesByIso[c.iso] = c;
      if ((window.__ORBE_FEATURES || []).length) applyVisitedFeatures(photos, countries);
      else pendingVisited = { photos: photos, countries: countries };
    }
    function ringContains(ring, x, y) {
      let inside = false;
      for (let i = 0, j = ring.length - 1; i < ring.length; j = i++) {
        const xi = ring[i][0], yi = ring[i][1], xj = ring[j][0], yj = ring[j][1];
        if (((yi > y) !== (yj > y)) && (x < ((xj - xi) * (y - yi)) / (yj - yi) + xi)) inside = !inside;
      }
      return inside;
    }

    // ── orientation helpers ──────────────────────────────────────────────────
    function quatToFace(lat, lng, tiltDeg) {
      const dir = latLngToVec3(lat, lng, 1).normalize();
      const q = new T.Quaternion().setFromUnitVectors(dir, new T.Vector3(0, 0, 1));
      if (tiltDeg) q.premultiply(new T.Quaternion().setFromAxisAngle(new T.Vector3(1, 0, 0), tiltDeg * RAD));
      return q;
    }

    // ── public: intro scroll ────────────────────────────────────────────────
    function setIntroProgress(p) {
      introP = clamp01(p);
      if (phase === 'country' || phase === 'flying') return;
      if (introP < 0.999) { setPhase('intro'); autoRotate = true; }
    }
    function isIntroDone() { return introP >= 0.999; }

    function enterInteractive() {
      if (phase === 'intro' || phase === 'loading') { curDist = DIST.globe; setPhase('globe'); fire('introdone'); }
    }

    // ── fly to country ───────────────────────────────────────────────────────
    function flyToCountry(iso) {
      const c = countriesByIso[iso];
      if (!c) return;
      currentCountryIso = iso;
      const q = quatToFace(c.lat, c.lng, -3);
      startFly(q, DIST.country, 1750, () => { setPhase('country'); arcTarget = 1; fire('countryenter', iso); });
      setPhase('flying'); autoRotate = false; vYaw = vPitch = 0;
    }
    function resetToGlobe() {
      clearClusters(); arcTarget = 0; hovered = null;
      startFly(new T.Quaternion(), DIST.globe, 1300, () => { setPhase('globe'); autoRotate = true; });
      setPhase('flying');
    }
    // Return to the space/intro view from any phase (the "Volver al espacio"
    // button). Bypasses setIntroProgress's country/flying guard.
    function resetToIntro() {
      fly = null;
      clearClusters(); arcTarget = 0; arcReveal = 0; hovered = null;
      vYaw = vPitch = 0;
      introP = 0; spin = 0; autoRotate = true;
      curDist = DIST.space; camera.position.z = DIST.space;
      canvas.style.cursor = ''; // drop any 'pointer'/'grab' left over from a dot/country hover
      setPhase('intro');
    }
    // synchronous jump (deep-link / verification): no animation. Defaults to
    // the first visited country when iso is omitted.
    function jumpToCountry(iso) {
      const c = countriesByIso[iso] || Object.values(countriesByIso)[0];
      if (!c) return;
      currentCountryIso = c.iso;
      orient.copy(quatToFace(c.lat, c.lng, -3));
      curDist = DIST.country; camera.position.z = curDist;
      vYaw = vPitch = 0; autoRotate = false;
      setPhase('country'); arcTarget = 1; arcReveal = 1; fire('countryenter', c.iso);
      renderer.render(scene, camera);
    }
    function renderNow() { for (const m of markers) m.appear = 1; renderer.render(scene, camera); }
    function devClickCluster(i) { if (markers[i]) fire('clusterclick', markers[i].cluster); }
    function startFly(toQuat, toDist, dur, done) {
      fly = { fromQ: orient.clone(), toQ: toQuat.clone(), fromD: curDist, toD: toDist, start: performance.now(), dur, done };
    }

    // ── markers / clusters ───────────────────────────────────────────────────
    // world units the camera resolves per CSS pixel at the marker shell. The
    // markers sit ~at the front of the globe (radius ~1) so the camera→marker
    // distance is curDist−1; combined with the vertical FOV this turns a target
    // pixel size into a three.js world scale (and back, for the px clamp).
    function worldPerPxNow() {
      const camDist = Math.max(0.25, curDist - 1.0);
      const h = canvas.clientHeight || window.innerHeight || 800;
      return (2 * Math.tan((camera.fov * 0.5) * RAD) * camDist) / h;
    }
    // robust angular "radius" (rad) of a country as seen from (lat,lng): the
    // Nth-percentile angular distance from the centre to the border vertices.
    // A percentile (not the max) so detached territories far from the mainland
    // — Canary Islands, Alaska, overseas France — don't blow up the size.
    function countryAngularRadius(iso, lat, lng) {
      const entry = iso ? featureByIso[iso] : null;
      if (!entry || !entry.feature.geometry) {
        if (iso && !warnedNoFeature.has(iso)) {
          warnedNoFeature.add(iso);
          console.warn('orbe: no world-atlas feature for country', iso, '— photo dots use the default size');
        }
        return DOT.defaultRho;
      }
      if (entry._rho != null && entry._rhoLat === lat && entry._rhoLng === lng) return entry._rho;
      const cv = latLngToVec3(lat, lng, 1).normalize();
      const g = entry.feature.geometry;
      const polys = g.type === 'Polygon' ? [g.coordinates] : g.type === 'MultiPolygon' ? g.coordinates : [];
      const ds = [];
      for (const poly of polys) {
        const ring = poly[0];
        const step = Math.max(1, Math.floor(ring.length / 120)); // ~120 samples/ring is plenty
        for (let i = 0; i < ring.length; i += step) {
          const p = latLngToVec3(ring[i][1], ring[i][0], 1).normalize();
          ds.push(Math.acos(Math.max(-1, Math.min(1, cv.dot(p))))); // angular distance centre→vertex
        }
      }
      if (!ds.length) return DOT.defaultRho;
      ds.sort((a, b) => a - b);
      // nearest-rank percentile (conservative: picks at or just below the pth value)
      const idx = Math.min(ds.length - 1, Math.max(0, Math.ceil(ds.length * DOT.radiusPctl) - 1));
      const rho = ds[idx];
      entry._rho = rho; entry._rhoLat = lat; entry._rhoLng = lng;
      return rho;
    }
    // fly-in centre for a country (its photo centroid), with a cluster-mean fallback
    function countryCenter(iso, clusters) {
      const c = iso ? countriesByIso[iso] : null;
      if (c) return { lat: c.lat, lng: c.lng };
      if (clusters && clusters.length) {
        let la = 0, lo = 0;
        for (const k of clusters) { la += k.lat; lo += k.lng; }
        return { lat: la / clusters.length, lng: lo / clusters.length };
      }
      return { lat: 0, lng: 0 };
    }
    // dot base sizes (world units) for the given country, adapted to its
    // apparent size and to the device. Also stashes markerCtx for resize.
    function computeMarkerBases(iso, clusters) {
      const ctr = countryCenter(iso, clusters);
      const rho = countryAngularRadius(iso, ctr.lat, ctr.lng);
      const touch = isTouchDevice();
      const frac = touch ? DOT.fracTouch : DOT.fracMouse;
      const minPx = touch ? DOT.minPxTouch : DOT.minPxMouse;
      const maxPx = touch ? DOT.maxPxTouch : DOT.maxPxMouse;
      const hitMinR = (touch ? DOT.hitMinPxTouch : DOT.hitMinPxMouse) * 0.5;
      const wpp = worldPerPxNow();
      // Country apparent diameter ≈ the chord of the spherical cap it covers: a
      // cap of angular radius rho spans 2·rho at the sphere centre, so its
      // straight-line diameter on the unit sphere is 2·sin(rho). Capped at
      // rho=π/2 where that chord peaks (a country never appears wider than 2R).
      let sprite = frac * 2 * Math.sin(Math.min(rho, Math.PI / 2));
      const px = Math.max(minPx, Math.min(maxPx, sprite / wpp)); // clamp the footprint, in px
      sprite = px * wpp;
      const hit = Math.max(0.55 * sprite, hitMinR * wpp);         // forgiving tap target
      markerCtx = { iso: iso, lat: ctr.lat, lng: ctr.lng };
      return { sprite: sprite, core: DOT.coreRatio * sprite, ring: DOT.ringRatio * sprite, hit: hit };
    }
    // resize → camera/viewport changed → re-scale existing dots in place
    function recomputeMarkerBases() {
      if (!markers.length || !markerCtx) return;
      const b = computeMarkerBases(markerCtx.iso, null);
      for (const m of markers) { m.coreBase = b.core; m.hitBase = b.hit; m.spriteBase = b.sprite; m.ringBase = b.ring; }
    }

    function showClusters(clusters, iso) {
      clearClusters();
      currentCountryIso = iso || currentCountryIso ||
        (clusters[0] && clusters[0].photos[0] && clusters[0].photos[0].country_iso) || null;
      const b = computeMarkerBases(currentCountryIso, clusters);
      for (const c of clusters) {
        const pos = latLngToVec3(c.lat, c.lng, 1.012);
        // visible bright core (unit sphere, scaled per-frame by coreBase)
        const mesh = new T.Mesh(
          new T.SphereGeometry(1, 16, 16),
          new T.MeshBasicMaterial({ color: 0xfff4e2 })
        );
        mesh.position.copy(pos);
        mesh.renderOrder = 3;
        // invisible, larger sphere used only for picking — gives a forgiving tap
        // target without enlarging the visible dot (colorWrite:false → renders nothing)
        const hit = new T.Mesh(
          new T.SphereGeometry(1, 12, 12),
          new T.MeshBasicMaterial({ colorWrite: false, depthWrite: false })
        );
        hit.position.copy(pos);
        hit.renderOrder = 1;
        const sprite = new T.Sprite(new T.SpriteMaterial({
          map: dotTex, color: accent, transparent: true, depthWrite: false,
          blending: T.AdditiveBlending, opacity: 0.55,
        }));
        sprite.position.copy(pos); sprite.renderOrder = 2;
        // unit ring (inner/outer 0.81/1.0) scaled per-frame by ringBase
        const ring = new T.Mesh(
          new T.RingGeometry(0.81, 1.0, 32),
          new T.MeshBasicMaterial({ color: 0xfff4e2, transparent: true, opacity: 0.6, side: T.DoubleSide, depthWrite: false })
        );
        ring.position.copy(pos);
        ring.lookAt(pos.clone().multiplyScalar(2));
        ring.renderOrder = 2;
        const m = {
          mesh, hit, sprite, ring, cluster: c, appear: 0,
          coreBase: b.core, hitBase: b.hit, spriteBase: b.sprite, ringBase: b.ring,
        };
        hit.userData.marker = m;
        markerGroup.add(sprite); markerGroup.add(ring); markerGroup.add(mesh); markerGroup.add(hit);
        markers.push(m);
      }
      buildArcs(clusters);
    }
    function clearClusters() {
      for (const m of markers) {
        markerGroup.remove(m.mesh); markerGroup.remove(m.hit); markerGroup.remove(m.sprite); markerGroup.remove(m.ring);
        m.mesh.geometry.dispose(); m.mesh.material.dispose();
        m.hit.geometry.dispose(); m.hit.material.dispose();
        m.ring.geometry.dispose(); m.ring.material.dispose();
        m.sprite.material.dispose(); // dotTex is shared — never disposed here
      }
      markers = [];
      disposeArcs();
    }
    function disposeArcs() {
      for (const a of arcs) {
        arcGroup.remove(a.mesh); a.mesh.geometry.dispose();
        if (a.comet) { arcGroup.remove(a.comet); a.comet.material.dispose(); } // dotTex is shared
      }
      arcs = [];
    }

    // ── route arcs (chronological journey within each trip) ──────────────────
    function buildArcs(clusters) {
      disposeArcs();
      // group clusters by trip, connect consecutive stops in date order
      const byTrip = {};
      for (const c of clusters) {
        const tid = c.photos[0] ? c.photos[0].trip_id : 0;
        (byTrip[tid] = byTrip[tid] || []).push(c);
      }
      for (const tid in byTrip) {
        const order = byTrip[tid].slice().sort((a, b) =>
          (a.photos[0].taken_at || '').localeCompare(b.photos[0].taken_at || ''));
        for (let i = 0; i < order.length - 1; i++) {
          const a = order[i], b = order[i + 1];
          const p0 = latLngToVec3(a.lat, a.lng, 1.012), p1 = latLngToVec3(b.lat, b.lng, 1.012);
          const dist = p0.distanceTo(p1);
          const mid = p0.clone().add(p1).multiplyScalar(0.5).normalize().multiplyScalar(1.012 + dist * 0.22);
          const curve = new T.QuadraticBezierCurve3(p0, mid, p1);
          const geo = new T.TubeGeometry(curve, 40, 0.0011, 8, false);
          const mat = new T.MeshBasicMaterial({
            color: accent, transparent: true, opacity: 0.0,
            blending: T.AdditiveBlending, depthWrite: false,
          });
          const mesh = new T.Mesh(geo, mat);
          arcGroup.add(mesh);
          // comet: a small additive glow that travels the curve once revealed
          const comet = new T.Sprite(new T.SpriteMaterial({
            map: dotTex, color: 0xfff2dc, transparent: true,
            blending: T.AdditiveBlending, depthWrite: false, opacity: 0,
          }));
          comet.scale.setScalar(0.016);
          arcGroup.add(comet);
          arcs.push({ mesh, mat, curve, comet });
        }
      }
    }

    // ── pointer interaction ──────────────────────────────────────────────────
    let lastX = 0, lastY = 0, downX = 0, downY = 0, downT = 0;
    const ndc = new T.Vector2();
    function setNDC(e) {
      const r = canvas.getBoundingClientRect();
      ndc.x = ((e.clientX - r.left) / r.width) * 2 - 1;
      ndc.y = -((e.clientY - r.top) / r.height) * 2 + 1;
    }
    function onDown(e) {
      if (phase !== 'globe' && phase !== 'country') return;
      dragging = true; hasDragged = false;
      lastX = downX = e.clientX; lastY = downY = e.clientY; downT = performance.now();
      vYaw = vPitch = 0; autoRotate = false;
      canvas.setPointerCapture && canvas.setPointerCapture(e.pointerId);
    }
    function onMove(e) {
      setNDC(e);
      if (dragging) {
        const dx = e.clientX - lastX, dy = e.clientY - lastY;
        lastX = e.clientX; lastY = e.clientY;
        if (Math.abs(e.clientX - downX) + Math.abs(e.clientY - downY) > 4) hasDragged = true;
        const k = 0.005;
        applyRotation(dx * k, dy * k);
        vYaw = dx * k; vPitch = dy * k;
      } else {
        updateHover();
      }
    }
    function onUp(e) {
      if (!dragging) return;
      dragging = false;
      const dt = performance.now() - downT;
      if (!hasDragged && dt < 350) handleClick();
      else { autoRotate = false; } // inertia continues; auto-rotate resumes when slow
    }
    function applyRotation(dyaw, dpitch) {
      const qY = new T.Quaternion().setFromAxisAngle(new T.Vector3(0, 1, 0), dyaw);
      const qX = new T.Quaternion().setFromAxisAngle(new T.Vector3(1, 0, 0), dpitch);
      orient.premultiply(qX); orient.premultiply(qY);
    }
    function updateHover() {
      if (phase === 'country') {
        raycaster.setFromCamera(ndc, camera);
        const hits = raycaster.intersectObjects(markers.map((m) => m.hit), false);
        const h = hits.length ? hits[0].object.userData.marker : null;
        if (h !== hovered) { hovered = h; fire('clusterhover', h ? h.cluster : null); }
        canvas.style.cursor = h ? 'pointer' : 'grab';
      } else if (phase === 'globe') {
        raycaster.setFromCamera(ndc, camera);
        const hit = raycaster.intersectObject(globe, false)[0];
        let iso = null;
        if (hit) {
          const local = globe.worldToLocal(hit.point.clone());
          const ll = vec3ToLatLng(local);
          iso = countryAt(ll.lat, ll.lng);
        }
        canvas.style.cursor = iso ? 'pointer' : 'grab';
        fire('countryhover', iso);
      } else canvas.style.cursor = 'default';
    }
    function handleClick() {
      raycaster.setFromCamera(ndc, camera);
      if (phase === 'country') {
        const hits = raycaster.intersectObjects(markers.map((m) => m.hit), false);
        if (hits.length) { fire('clusterclick', hits[0].object.userData.marker.cluster); return; }
      }
      if (phase === 'globe') {
        const hit = raycaster.intersectObject(globe, false)[0];
        if (hit) {
          const local = globe.worldToLocal(hit.point.clone());
          const ll = vec3ToLatLng(local);
          const iso = countryAt(ll.lat, ll.lng);
          if (iso) { fire('countryclick', iso); }
        }
      }
    }
    canvas.addEventListener('pointerdown', onDown);
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);

    // project a 3D world point to screen px (for HTML popovers anchored to dots)
    function projectToScreen(worldVec) {
      const v = worldVec.clone().project(camera);
      const r = canvas.getBoundingClientRect();
      return {
        x: r.left + (v.x * 0.5 + 0.5) * r.width,
        y: r.top + (-v.y * 0.5 + 0.5) * r.height,
        visible: v.z < 1,
      };
    }
    function clusterScreenPos(cluster) {
      const m = markers.find((mm) => mm.cluster === cluster);
      if (!m) return null;
      const world = m.mesh.getWorldPosition(new T.Vector3());
      // hidden if on far side of globe
      const camDir = camera.position.clone().sub(world).normalize();
      const nrm = world.clone().normalize();
      const front = camDir.dot(nrm) > -0.1;
      const s = projectToScreen(world);
      s.visible = s.visible && front;
      return s;
    }
    function latLngScreenPos(lat, lng, r) {
      const local = latLngToVec3(lat, lng, r || 1.04);
      const world = globeGroup.localToWorld(local.clone());
      const camDir = camera.position.clone().sub(world).normalize();
      const front = camDir.dot(world.clone().normalize()) > -0.05;
      const s = projectToScreen(world);
      s.visible = s.visible && front;
      return s;
    }

    // ── resize ───────────────────────────────────────────────────────────────
    function resize() {
      const w = canvas.clientWidth || window.innerWidth;
      const h = canvas.clientHeight || window.innerHeight;
      renderer.setSize(w, h, false);
      camera.aspect = w / h; camera.updateProjectionMatrix();
      recomputeMarkerBases(); // viewport/device may have changed → rescale dots
    }
    window.addEventListener('resize', resize);

    // ── render loop ──────────────────────────────────────────────────────────
    const clock = new T.Clock();
    function frame() {
      const dt = Math.min(clock.getDelta(), 0.05);
      pulse += dt;
      stars.material.uniforms.uTime.value = pulse;

      // intro: camera distance + auto spin
      if (phase === 'intro' || phase === 'loading') {
        curDist = DIST.space + (DIST.intro - DIST.space) * easeInOut(introP);
        spin += dt * 0.06 * tweaks.rotate;
        orient.setFromAxisAngle(new T.Vector3(0, 1, 0), spin + introP * Math.PI * 0.6);
        camera.position.z = curDist;
      } else if (phase === 'flying' && fly) {
        const k = easeInOut(clamp01((performance.now() - fly.start) / fly.dur));
        orient.copy(fly.fromQ).slerp(fly.toQ, k);
        curDist = fly.fromD + (fly.toD - fly.fromD) * k;
        camera.position.z = curDist;
        if (k >= 1) { const d = fly.done; fly = null; d && d(); }
      } else {
        // globe / country: inertia + idle auto-rotate
        if (!dragging) {
          if (Math.abs(vYaw) > 0.00001 || Math.abs(vPitch) > 0.00001) {
            applyRotation(vYaw, vPitch);
            vYaw *= 0.95; vPitch *= 0.95;
            if (Math.abs(vYaw) < 0.0002 && Math.abs(vPitch) < 0.0002) { vYaw = vPitch = 0; }
          } else if (autoRotate && phase === 'globe') {
            applyRotation(0.0006 * tweaks.rotate, 0);
          } else if (phase === 'globe' && !autoRotate) {
            autoRotate = true;
          }
        }
        camera.position.z += (curDist - camera.position.z) * 0.1;
      }
      globeGroup.quaternion.copy(orient);

      // visited glow pulse — only once the emissive map exists; with no map the
      // white emissive would light the whole sphere up as a glowing white ball
      visitedGlow = 0.6 + 0.35 * (0.5 + 0.5 * Math.sin(pulse * 1.6));
      globeMat.emissiveIntensity = globeMat.emissiveMap
        ? ((phase === 'country') ? visitedGlow * 0.5 : visitedGlow) : 0;

      // atmosphere intensity
      atmo.material.uniforms.uIntensity.value = tweaks.atmo;
      atmo.material.uniforms.uColor2.value = accent;

      // markers animate (appear pop + hover scale + ring pulse). Sizes come from
      // the per-country/-device bases computed in computeMarkerBases.
      for (const m of markers) {
        m.appear = Math.min(1, m.appear + dt * 2.2);
        const ap = easeInOut(m.appear);
        const hv = (hovered === m) ? 1.4 : 1;
        m.sprite.scale.setScalar(m.spriteBase * ap * hv);
        m.mesh.scale.setScalar(m.coreBase * ap * hv);
        m.hit.scale.setScalar(m.hitBase * Math.max(ap, 0.5)); // pickable almost immediately
        const rp = 1 + 0.28 * Math.sin(pulse * 2.4);
        m.ring.scale.setScalar(m.ringBase * ap * rp);
        m.ring.material.opacity = 0.36 * ap * (1.1 - 0.3 * Math.sin(pulse * 2.4));
      }

      // arcs reveal + comet
      arcReveal += (arcTarget - arcReveal) * Math.min(1, dt * 2.5);
      if (tweaks.arcs) {
        arcGroup.visible = true;
        arcs.forEach((a, i) => {
          const local = clamp01((arcReveal * (arcs.length + 1)) - i);
          a.mat.opacity = 0.34 * local;
          if (a.comet) {
            const t = (pulse * 0.13 + i * 0.37) % 1;
            a.curve.getPoint(t, a.comet.position);
            a.comet.material.opacity = local * Math.sin(Math.PI * t) * 0.9;
          }
        });
      } else arcGroup.visible = false;

      // clouds: drift on their own axis; thin out when flown into a country
      const cloudTarget = !tweaks.clouds ? 0 : (phase === 'country' ? 0.10 : phase === 'flying' ? 0.18 : 0.34);
      cloudMat.opacity += (cloudTarget - cloudMat.opacity) * Math.min(1, dt * 1.6);
      clouds.visible = cloudMat.opacity > 0.005;
      clouds.rotation.y += dt * 0.0045;

      updateMeteors(dt);

      stars.visible = tweaks.stars;
      sceneRoot.rotation.y = Math.sin(pulse * 0.05) * 0.01; // subtle parallax

      renderer.render(scene, camera);
      requestAnimationFrame(frame);
    }

    // ── tweaks ───────────────────────────────────────────────────────────────
    function setTweaks(t) {
      const prevLand = tweaks.land, prevAccent = tweaks.accent;
      Object.assign(tweaks, t);
      if (t.accent) accent = new T.Color(t.accent);
      if (t.land !== prevLand || t.accent !== prevAccent) buildTexture();
    }

    resize();
    loadGeo();
    requestAnimationFrame(frame);

    return {
      on, setIntroProgress, isIntroDone, enterInteractive,
      flyToCountry, resetToGlobe, resetToIntro, showClusters, clearClusters,
      clusterScreenPos, latLngScreenPos, setTweaks, setVisited,
      jumpToCountry, renderNow, devClickCluster,
      get phase() { return phase; },
      latLngToVec3,
    };
  }

  window.OrbeGlobe = { init };
})();
