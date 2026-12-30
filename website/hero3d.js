import * as THREE from "./vendor/three/three.module.js";

/* Snet logo geometry: three white glyph shapes + green dot.
   Coordinates are kept in the original logo transform space and mapped to
   the 48x48 logo box on demand. No runtime fetch is required, so the same
   visual works in the offline standalone build. */
const LOGO_PATHS = [
  "M0.25342178 143.31741C-2.5780296 142.68448 -5.1462059 140.91458 -6.709774 138.20639C-9.6741104 133.07202 -7.9123192 126.49692 -2.7779446 123.53259C-2.7590294 123.52167 -2.7400856 123.5108 -2.7211285 123.5L-1.4439793 125.7121C-5.3260651 127.9534 -6.6581573 132.92484 -4.4168396 136.80692C-3.2168312 138.88538 -1.2342319 140.23288 0.94477272 140.69235C0.89010429 141.14902 0.80089569 141.60361 0.6795578 142.05637C0.56341362 142.48984 0.42096901 142.91 0.25221443 143.31693L0.25342178 143.31741Z",
  "M-18.211201 135.67996C-15.375092 136.31061 -12.80196 138.08167 -11.23621 140.79361C-8.2718697 145.92801 -10.03368 152.50308 -15.168037 155.46744C-15.186958 155.47836 -15.205906 155.48923 -15.224857 155.5L-16.50201 153.28793C-12.61993 151.0466 -11.287838 146.07516 -13.52916 142.19308C-14.726967 140.11844 -16.704521 138.77203 -18.878838 138.31018C-18.823986 137.82266 -18.731064 137.33737 -18.601582 136.85416C-18.49369 136.45151 -18.363094 136.06027 -18.209797 135.68054L-18.211201 135.67996Z",
  "M2.6285439 132.70486C6.3339405 139.1228 4.1317101 147.34171 -2.2862396 151.04712C-5.0948792 152.66867 -8.2484283 153.15884 -11.217655 152.65945C-10.647442 151.84338 -10.193951 150.96848 -9.8565674 150.03516C-7.7610245 150.21561 -5.5914574 149.77881 -3.6333828 148.64832C1.4540215 145.71109 3.1996937 139.19611 0.2624855 134.1087C-0.83717155 132.20404 -2.4383278 130.76776 -4.2782936 129.87027C-4.0366497 129.27515 -3.7192822 128.71817 -3.3271942 128.19894C-3.1492271 127.96329 -2.9595051 127.74039 -2.7580166 127.53024C-0.57996368 128.67117 1.3100395 130.42111 2.6285439 132.70486ZM-15.153206 151.35251C-17.367996 150.21393 -19.291885 148.44739 -20.628494 146.13232C-24.3339 139.71436 -22.131668 131.49545 -15.713707 127.79007C-12.875294 126.15134 -9.6846352 125.66806 -6.6879349 126.19397C-7.2689533 127.01135 -7.732132 127.88812 -8.0777779 128.82401C-10.165981 128.6489 -12.326481 129.08664 -14.277115 130.21286C-19.364513 133.15005 -21.110195 139.66501 -18.17297 144.75241C-17.076893 146.65091 -15.482613 148.08401 -13.650188 148.98209C-13.896187 149.60764 -14.224415 150.19171 -14.634315 150.73453C-14.797737 150.95093 -14.971085 151.15656 -15.154327 151.35144L-15.153206 151.35251Z",
];
const LOGO_TX = 33;
const LOGO_TY = -115.5;
const LOGO_DOT = { x: 24.008, y: 23.926, r: 1.9286 };

const BG_VERT = `
  varying vec2 vUv;
  void main() {
    vUv = uv;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;
const BG_FRAG = `
  precision highp float;
  varying vec2 vUv;
  uniform float uAspect;
  uniform vec2 uLogo;
  uniform float uGlow;

  void main() {
    vec2 p = vec2(vUv.x, 1.0 - vUv.y);
    float r = length((p - vec2(0.52, 0.45)) * vec2(uAspect, 1.0));
    vec3 top = vec3(0.0275, 0.0392, 0.0706);
    vec3 bottom = vec3(0.0118, 0.0157, 0.0275);
    vec3 col = mix(top, bottom, smoothstep(0.0, 0.95, r));
    float aura = 1.0 - smoothstep(0.0, 0.42, length((p - uLogo) * vec2(uAspect, 1.0)));
    col += vec3(0.018, 0.038, 0.095) * aura * uGlow;
    col *= 1.0 - 0.28 * smoothstep(0.72, 1.25, r);
    gl_FragColor = vec4(col, 1.0);
  }
`;
const BEAM_VERT = `
  attribute float aAcross;
  attribute float aAlong;
  varying float vAcross;
  varying float vAlong;
  void main() {
    vAcross = aAcross;
    vAlong = aAlong;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;
const BEAM_FRAG = `
  precision highp float;
  uniform float uProgress;
  uniform float uAlpha;
  uniform float uTime;
  uniform float uSeed;
  varying float vAcross;
  varying float vAlong;
  void main() {
    float d = abs(vAcross * 2.0 - 1.0);
    float glow = pow(max(0.0, 1.0 - d), 2.8);
    float core = smoothstep(0.15, 0.0, d);
    float reveal = smoothstep(0.0, 0.025, uProgress - vAlong);
    float tail = smoothstep(0.0, 0.06, vAlong);
    float pulsePos = fract(uTime * 0.22 + uSeed);
    float pulse = exp(-pow((vAlong - pulsePos) * 15.0, 2.0)) * 0.95;
    pulse += exp(-pow((vAlong - fract(pulsePos + 0.17)) * 20.0, 2.0)) * 0.45;
    float a = (glow * 0.25 + core * 0.9 + pulse * (glow * 0.55 + core * 0.95)) * reveal * tail * uAlpha;
    vec3 col = mix(vec3(0.30, 0.52, 1.0), vec3(0.84, 0.93, 1.0), core);
    gl_FragColor = vec4(col * a, 1.0);
  }
`;
const PARTICLE_VERT = `
  attribute float aSize;
  attribute float aAlpha;
  varying float vAlpha;
  uniform float uPixelRatio;
  void main() {
    vAlpha = aAlpha;
    gl_PointSize = aSize * uPixelRatio;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;
const PARTICLE_FRAG = `
  precision highp float;
  varying float vAlpha;
  void main() {
    vec2 d = gl_PointCoord - vec2(0.5);
    float dist = length(d);
    float core = smoothstep(0.5, 0.0, dist);
    float glow = exp(-dist * dist * 10.0);
    float alpha = (core + glow * 0.6) * vAlpha;
    if (alpha < 0.012) discard;
    gl_FragColor = vec4(vec3(0.55, 0.72, 1.0) * alpha, 1.0);
  }
`;

const GATHER_SECONDS = 3.0;
const HOLD_SECONDS = 3.4;
const RELEASE_SECONDS = 1.15;
const GAP_SECONDS = 1.85;
const CLICK_RELEASE_SECONDS = 0.55;
const CLICK_GAP_SECONDS = 1.05;
const BEAM_SEGMENTS = 30;

function clamp01(v) {
  return Math.max(0, Math.min(1, v));
}
function smoothstep(a, b, x) {
  const t = clamp01((x - a) / Math.max(0.0001, b - a));
  return t * t * (3 - 2 * t);
}

function sampleLogoPaths() {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("aria-hidden", "true");
  svg.style.cssText =
    "position:absolute;left:-9999px;top:-9999px;width:0;height:0;overflow:hidden;pointer-events:none";
  document.body.appendChild(svg);
  const paths = LOGO_PATHS.map((d) => {
    const el = document.createElementNS(ns, "path");
    el.setAttribute("d", d);
    svg.appendChild(el);
    return el;
  });
  const result = paths.map((el) => {
    const points = [];
    let length = 0;
    try {
      length = el.getTotalLength();
    } catch (e) {
      length = 0;
    }
    if (length > 0) {
      for (let i = 0; i <= 48; i += 1) {
        const p = el.getPointAtLength((length * i) / 48);
        points.push({
          x: (p.x + LOGO_TX - 24) / 48,
          y: (p.y + LOGO_TY - 24) / 48,
        });
      }
    } else {
      points.push({ x: 0, y: 0 });
    }
    return points;
  });
  document.body.removeChild(svg);
  return result;
}

function createLogoLayers() {
  const SIZE = 512;
  const s = SIZE / 48;
  const layerForPath = (d) => {
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = SIZE;
    const g = canvas.getContext("2d");
    const base = new Path2D(d);
    let path = base;
    let transformed = false;
    try {
      const matrix = new DOMMatrix([s, 0, 0, s, LOGO_TX * s, LOGO_TY * s]);
      path = new Path2D();
      path.addPath(base, matrix);
      transformed = true;
    } catch (e) {
      transformed = false;
    }
    if (transformed) {
      g.shadowColor = "rgba(91,150,255,0.95)";
      g.shadowBlur = 22;
      g.fillStyle = "#a9c8ff";
      g.fill(path);
      g.shadowBlur = 10;
      g.fillStyle = "#eef5ff";
      g.fill(path);
      g.shadowBlur = 0;
      g.fillStyle = "#fbfdff";
      g.fill(path);
    } else {
      g.setTransform(s, 0, 0, s, LOGO_TX * s, LOGO_TY * s);
      g.fillStyle = "#f4f8ff";
      g.fill(base);
    }
    return canvas;
  };

  const dotCanvas = document.createElement("canvas");
  dotCanvas.width = dotCanvas.height = SIZE;
  const dg = dotCanvas.getContext("2d");
  const dx = LOGO_DOT.x * s;
  const dy = LOGO_DOT.y * s;
  const dr = LOGO_DOT.r * s;
  dg.shadowColor = "rgba(61,184,110,0.95)";
  dg.shadowBlur = 26;
  dg.fillStyle = "#3db86e";
  dg.beginPath();
  dg.arc(dx, dy, dr, 0, Math.PI * 2);
  dg.fill();
  dg.shadowBlur = 0;
  const grad = dg.createRadialGradient(
    dx - dr * 0.25,
    dy - dr * 0.25,
    dr * 0.1,
    dx,
    dy,
    dr * 1.15
  );
  grad.addColorStop(0, "#c6ffe0");
  grad.addColorStop(0.45, "#4dd88a");
  grad.addColorStop(1, "#239c5b");
  dg.fillStyle = grad;
  dg.beginPath();
  dg.arc(dx, dy, dr, 0, Math.PI * 2);
  dg.fill();

  return {
    paths: LOGO_PATHS.map(layerForPath),
    dot: dotCanvas,
  };
}

function buildBeamSpecs(sample, isMobile) {
  const pointFor = (pathIndex, at) => {
    const arr = sample[pathIndex];
    return arr[Math.max(0, Math.min(arr.length - 1, Math.round(at * (arr.length - 1))))];
  };
  const dot = {
    x: (LOGO_DOT.x - 24) / 48,
    y: (LOGO_DOT.y - 24) / 48,
  };
  const mainSpecs = isMobile
    ? [
        { path: 0, at: 0.5 },
        { path: 1, at: 0.45 },
        { path: 2, at: 0.55 },
        { dot: true },
        { path: 0, at: 0.82 },
      ]
    : [
        { path: 0, at: 0.5 },
        { path: 1, at: 0.45 },
        { path: 2, at: 0.55 },
        { dot: true },
        { path: 0, at: 0.82 },
        { path: 1, at: 0.78 },
        { path: 2, at: 0.18 },
      ];
  const mainSources = isMobile
    ? [
        [0.05, -0.08],
        [0.86, -0.06],
        [1.07, 0.34],
        [0.74, 1.08],
        [0.24, 1.08],
      ]
    : [
        [0.34, -0.08],
        [0.58, -0.1],
        [0.84, -0.06],
        [1.07, 0.26],
        [1.07, 0.76],
        [0.7, 1.08],
        [0.4, 1.08],
      ];
  const auxSpecs = isMobile
    ? [{ path: 1, at: 0.78 }]
    : [
        { path: 0, at: 0.16 },
        { path: 1, at: 0.86 },
        { path: 2, at: 0.84 },
      ];
  const auxSources = isMobile
    ? [[-0.06, 0.56]]
    : [
        [-0.06, 0.18],
        [1.08, 0.5],
        [0.1, 1.08],
      ];
  const bends = [0.11, -0.14, 0.1, -0.08, 0.13, -0.1, 0.09];
  const build = (spec, source, index, alpha, aux) => {
    const target = spec.dot ? dot : pointFor(spec.path, spec.at);
    return {
      tx: target.x,
      ty: target.y,
      sx: source[0],
      sy: source[1],
      alpha,
      bend: (aux ? 0.7 : 1) * bends[index % bends.length],
      seed: Math.random() * 10,
      delay: aux ? 0.12 + index * 0.03 : index * 0.035,
      halfWidth: aux ? 7 : 12,
      aux,
    };
  };
  return [
    ...mainSpecs.map((s, i) => build(s, mainSources[i], i, 1, false)),
    ...auxSpecs.map((s, i) => build(s, auxSources[i], i + 2, 0.34, true)),
  ];
}

function bootHeroBackground() {
  const canvas = document.getElementById("hero-canvas");
  if (!canvas) return;
  let renderer;
  try {
    renderer = new THREE.WebGLRenderer({
      canvas,
      antialias: false,
      alpha: false,
      powerPreference: "high-performance",
    });
  } catch (e) {
    return;
  }

  const scene = new THREE.Scene();
  const camera = new THREE.OrthographicCamera(0, 1, 1, 0, -10, 10);
  const motionQuery = window.matchMedia("(prefers-reduced-motion: reduce)");
  let reduced = motionQuery.matches;
  let isMobile = window.innerWidth < 768;
  let width = 1;
  let height = 1;
  let logoSize = 240;

  /* Background plane */
  const bgMaterial = new THREE.ShaderMaterial({
    uniforms: {
      uAspect: { value: 1 },
      uLogo: { value: new THREE.Vector2(0.63, 0.44) },
      uGlow: { value: 1 },
    },
    vertexShader: BG_VERT,
    fragmentShader: BG_FRAG,
    depthTest: false,
    depthWrite: false,
  });
  const bgMesh = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), bgMaterial);
  bgMesh.position.z = -1;
  bgMesh.frustumCulled = false;
  bgMesh.renderOrder = 0;
  scene.add(bgMesh);

  /* Logo layers */
  const sample = sampleLogoPaths();
  const logoCanvases = createLogoLayers();
  const logoTexPaths = logoCanvases.paths.map((c) => new THREE.CanvasTexture(c));
  const logoTexDot = new THREE.CanvasTexture(logoCanvases.dot);
  const logoMaterial = (map) =>
    new THREE.MeshBasicMaterial({
      map,
      transparent: true,
      opacity: 0,
      blending: THREE.AdditiveBlending,
      depthTest: false,
      depthWrite: false,
    });
  const logoLayers = [
    ...logoTexPaths.map((map, index) => ({
      mesh: new THREE.Mesh(new THREE.PlaneGeometry(1, 1), logoMaterial(map)),
      start: [0.24, 0.4, 0.56][index],
      span: 0.2,
      dot: false,
    })),
    {
      mesh: new THREE.Mesh(new THREE.PlaneGeometry(1, 1), logoMaterial(logoTexDot)),
      start: 0.78,
      span: 0.2,
      dot: true,
    },
  ];
  logoLayers.forEach((layer) => {
    layer.mesh.position.z = 0.25;
    layer.mesh.renderOrder = 3;
    layer.mesh.frustumCulled = false;
    scene.add(layer.mesh);
  });

  /* Beam meshes */
  let beams = buildBeamSpecs(sample, isMobile).map((spec) => {
    const positions = new Float32Array((BEAM_SEGMENTS + 1) * 2 * 3);
    const across = new Float32Array((BEAM_SEGMENTS + 1) * 2);
    const along = new Float32Array((BEAM_SEGMENTS + 1) * 2);
    const indices = [];
    for (let i = 0; i <= BEAM_SEGMENTS; i += 1) {
      across[i * 2] = 0;
      across[i * 2 + 1] = 1;
      const t = i / BEAM_SEGMENTS;
      along[i * 2] = t;
      along[i * 2 + 1] = t;
      if (i < BEAM_SEGMENTS) {
        const a = i * 2;
        indices.push(a, a + 1, a + 2, a + 1, a + 3, a + 2);
      }
    }
    const geo = new THREE.BufferGeometry();
    geo.setAttribute("position", new THREE.BufferAttribute(positions, 3).setUsage(THREE.DynamicDrawUsage));
    geo.setAttribute("aAcross", new THREE.BufferAttribute(across, 1));
    geo.setAttribute("aAlong", new THREE.BufferAttribute(along, 1));
    geo.setIndex(indices);
    const mat = new THREE.ShaderMaterial({
      uniforms: {
        uProgress: { value: 0 },
        uAlpha: { value: 0 },
        uTime: { value: 0 },
        uSeed: { value: spec.seed },
      },
      vertexShader: BEAM_VERT,
      fragmentShader: BEAM_FRAG,
      transparent: true,
      depthTest: false,
      depthWrite: false,
      blending: THREE.AdditiveBlending,
      side: THREE.DoubleSide,
    });
    const mesh = new THREE.Mesh(geo, mat);
    mesh.frustumCulled = false;
    mesh.renderOrder = 2;
    mesh.visible = false;
    scene.add(mesh);
    return { spec, mesh, geo, mat };
  });

  /* Ambient particles */
  const particleCount = reduced ? 48 : isMobile ? 60 : 160;
  const pPositions = new Float32Array(particleCount * 3);
  const pSizes = new Float32Array(particleCount);
  const pAlphas = new Float32Array(particleCount);
  const pBaseAlphas = new Float32Array(particleCount);
  const particles = [];
  for (let i = 0; i < particleCount; i += 1) {
    const p = {
      x: Math.random(),
      y: Math.random(),
      vx: (Math.random() - 0.5) * 0.012,
      vy: (Math.random() - 0.5) * 0.008,
      size: 1.4 + Math.random() * 2.2,
      alpha: 0.18 + Math.random() * 0.34,
      phase: Math.random() * Math.PI * 2,
      speed: 0.4 + Math.random() * 1.0,
    };
    particles.push(p);
    pBaseAlphas[i] = p.alpha;
    pSizes[i] = p.size;
  }
  const pGeo = new THREE.BufferGeometry();
  pGeo.setAttribute("position", new THREE.BufferAttribute(pPositions, 3).setUsage(THREE.DynamicDrawUsage));
  pGeo.setAttribute("aSize", new THREE.BufferAttribute(pSizes, 1));
  pGeo.setAttribute("aAlpha", new THREE.BufferAttribute(pAlphas, 1).setUsage(THREE.DynamicDrawUsage));
  const pMat = new THREE.ShaderMaterial({
    uniforms: { uPixelRatio: { value: 1 } },
    vertexShader: PARTICLE_VERT,
    fragmentShader: PARTICLE_FRAG,
    transparent: true,
    depthTest: false,
    depthWrite: false,
    blending: THREE.AdditiveBlending,
  });
  const points = new THREE.Points(pGeo, pMat);
  points.frustumCulled = false;
  points.renderOrder = 1;
  scene.add(points);

  const pointer = {
    x: 0,
    y: 0,
    tx: 0,
    ty: 0,
    active: false,
    strength: 0,
    touchDown: false,
  };
  const cycle = { phase: "gather", elapsed: 0, gapSeconds: GAP_SECONDS };
  const enterPhase = (phase, gapSeconds = GAP_SECONDS) => {
    cycle.phase = phase;
    cycle.elapsed = 0;
    cycle.gapSeconds = gapSeconds;
  };
  const triggerReform = () => {
    if (reduced) return;
    if (cycle.phase === "gap") enterPhase("gather");
    else enterPhase("click");
  };
  const updateCycle = (dt) => {
    if (reduced) return;
    cycle.elapsed += dt;
    if (cycle.phase === "gather" && cycle.elapsed >= GATHER_SECONDS) enterPhase("hold");
    else if (cycle.phase === "hold" && cycle.elapsed >= HOLD_SECONDS) enterPhase("release");
    else if (cycle.phase === "release" && cycle.elapsed >= RELEASE_SECONDS)
      enterPhase("gap", GAP_SECONDS);
    else if (cycle.phase === "click" && cycle.elapsed >= CLICK_RELEASE_SECONDS)
      enterPhase("gap", CLICK_GAP_SECONDS);
    else if (cycle.phase === "gap" && cycle.elapsed >= cycle.gapSeconds) enterPhase("gather");
  };

  const getLogoCenter = () => {
    const baseX = isMobile ? 0.5 : 0.6;
    const baseY = isMobile ? 0.38 : 0.45;
    const px = pointer.x - width * 0.5;
    const py = pointer.y - height * 0.5;
    return {
      x: width * baseX + px * 0.022 * pointer.strength,
      y: height * baseY + py * 0.018 * pointer.strength,
    };
  };

  const updateBeamGeometry = (beam, center, time) => {
    const spec = beam.spec;
    const sx = spec.sx * width;
    const sy = spec.sy * height;
    const tx = center.x + spec.tx * logoSize;
    const ty = center.y + spec.ty * logoSize;
    const dx = tx - sx;
    const dy = ty - sy;
    const len = Math.hypot(dx, dy) || 1;
    const wobble = Math.sin(time * 0.55 + spec.seed) * 0.018;
    const bow = (spec.bend + wobble) * len;
    const nx = -dy / len;
    const ny = dx / len;
    const p0x = sx;
    const p0y = sy;
    const p1x = sx + dx * 0.32 + nx * bow;
    const p1y = sy + dy * 0.32 + ny * bow;
    const p2x = sx + dx * 0.68 + nx * bow * 0.62;
    const p2y = sy + dy * 0.68 + ny * bow * 0.62;
    const p3x = tx;
    const p3y = ty;
    const pos = beam.geo.attributes.position.array;
    const half = spec.halfWidth;
    for (let i = 0; i <= BEAM_SEGMENTS; i += 1) {
      const t = i / BEAM_SEGMENTS;
      const mt = 1 - t;
      const x =
        mt * mt * mt * p0x +
        3 * mt * mt * t * p1x +
        3 * mt * t * t * p2x +
        t * t * t * p3x;
      const y =
        mt * mt * mt * p0y +
        3 * mt * mt * t * p1y +
        3 * mt * t * t * p2y +
        t * t * t * p3y;
      const txD =
        3 * mt * mt * (p1x - p0x) +
        6 * mt * t * (p2x - p1x) +
        3 * t * t * (p3x - p2x);
      const tyD =
        3 * mt * mt * (p1y - p0y) +
        6 * mt * t * (p2y - p1y) +
        3 * t * t * (p3y - p2y);
      const dLen = Math.hypot(txD, tyD) || 1;
      const perpX = -tyD / dLen;
      const perpY = txD / dLen;
      const lx = x + perpX * half;
      const ly = y + perpY * half;
      const rx = x - perpX * half;
      const ry = y - perpY * half;
      const idx = i * 2 * 3;
      pos[idx] = lx;
      pos[idx + 1] = height - ly;
      pos[idx + 2] = 0.12;
      pos[idx + 3] = rx;
      pos[idx + 4] = height - ry;
      pos[idx + 5] = 0.12;
    }
    beam.geo.attributes.position.needsUpdate = true;
  };

  const resize = () => {
    const parent = canvas.parentElement;
    const nw = Math.max(1, parent?.clientWidth || canvas.clientWidth || window.innerWidth);
    const nh = Math.max(1, parent?.clientHeight || canvas.clientHeight || window.innerHeight);
    width = nw;
    height = nh;
    isMobile = window.innerWidth < 768;
    logoSize = Math.max(
      146,
      Math.min(isMobile ? width * 0.62 : width * 0.255, height * 0.42, 360)
    );
    const baseDpr = Math.min(window.devicePixelRatio || 1, 1.5);
    const targetPixels = isMobile ? 480000 : 380000;
    const raw = width * height * baseDpr * baseDpr;
    const dpr = Math.max(0.55, baseDpr * Math.min(1, Math.sqrt(targetPixels / raw)));
    renderer.setPixelRatio(dpr);
    renderer.setSize(width, height, false);
    camera.left = 0;
    camera.right = width;
    camera.top = height;
    camera.bottom = 0;
    camera.updateProjectionMatrix();
    bgMesh.position.set(width / 2, height / 2, -1);
    bgMesh.scale.set(width, height, 1);
    bgMaterial.uniforms.uAspect.value = width / height;
    pMat.uniforms.uPixelRatio.value = dpr;
    if (!pointer.active) {
      pointer.x = pointer.tx = width * 0.5;
      pointer.y = pointer.ty = height * 0.5;
    }
    if (reduced) staticDirty = true;
  };

  const setPointer = (clientX, clientY) => {
    const rect = canvas.getBoundingClientRect();
    const x = clientX - rect.left;
    const y = clientY - rect.top;
    if (x < 0 || x > rect.width || y < 0 || y > rect.height) {
      pointer.active = false;
      return false;
    }
    pointer.tx = x;
    pointer.ty = y;
    pointer.active = true;
    return true;
  };
  const onPointerMove = (e) => {
    if (e.pointerType === "touch" && !pointer.touchDown) return;
    setPointer(e.clientX, e.clientY);
  };
  const onPointerDown = (e) => {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    if (
      e.target?.closest?.(
        "a, button, input, textarea, select, [role='button']"
      )
    )
      return;
    if (!setPointer(e.clientX, e.clientY)) return;
    if (e.pointerType === "touch") pointer.touchDown = true;
    triggerReform();
  };
  const onPointerUp = (e) => {
    if (e.pointerType === "touch") {
      pointer.touchDown = false;
      pointer.active = false;
    }
  };
  const onLeave = () => {
    pointer.active = false;
  };
  window.addEventListener("pointermove", onPointerMove, { passive: true });
  window.addEventListener("pointerdown", onPointerDown, { passive: true });
  window.addEventListener("pointerup", onPointerUp, { passive: true });
  window.addEventListener("pointercancel", onPointerUp, { passive: true });
  window.addEventListener("blur", onLeave);
  document.documentElement.addEventListener("mouseleave", onLeave);
  window.addEventListener("resize", resize);
  if (canvas.parentElement) {
    new ResizeObserver(resize).observe(canvas.parentElement);
  }

  let inView = true;
  if ("IntersectionObserver" in window) {
    new IntersectionObserver(
      (entries) => {
        entries.forEach((entry) => {
          inView = entry.isIntersecting;
        });
      },
      { threshold: 0.02 }
    ).observe(canvas);
  }

  let time = 0;
  let staticDirty = true;
  const logoStart = [0.24, 0.4, 0.56, 0.78];
  const updateVisuals = (dt) => {
    const activeReduced = reduced;
    if (!activeReduced) {
      time += dt;
      updateCycle(dt);
      pointer.x += (pointer.tx - pointer.x) * Math.min(1, dt * 10);
      pointer.y += (pointer.ty - pointer.y) * Math.min(1, dt * 10);
      if (pointer.active) pointer.strength = Math.min(1, pointer.strength + dt * 3);
      else pointer.strength = Math.max(0, pointer.strength - dt / 1.2);
    } else {
      pointer.strength = 0;
      if (!staticDirty) return;
      staticDirty = false;
    }

    const center = getLogoCenter();
    bgMaterial.uniforms.uLogo.value.set(center.x / width, center.y / height);
    bgMaterial.uniforms.uGlow.value = activeReduced ? 0.75 : 0.9;

    const phase = reduced ? "hold" : cycle.phase;
    const elapsed = cycle.elapsed;
    let gatherP = 1;
    let releaseP = 0;
    let beamHold = 1;
    if (!reduced) {
      if (phase === "gather") {
        gatherP = clamp01(elapsed / GATHER_SECONDS);
        beamHold = 1;
      } else if (phase === "hold") {
        beamHold = 0.46 + 0.06 * Math.sin(time * 1.6);
      } else if (phase === "release" || phase === "click") {
        releaseP = clamp01(
          elapsed / (phase === "click" ? CLICK_RELEASE_SECONDS : RELEASE_SECONDS)
        );
        beamHold = 1 - releaseP;
      } else if (phase === "gap") {
        gatherP = 0;
        beamHold = 0;
        releaseP = 1;
      }
    }

    // Logo layers
    for (let i = 0; i < logoLayers.length; i += 1) {
      const layer = logoLayers[i];
      let alpha = 0;
      if (reduced) alpha = 1;
      else if (phase === "gather") {
        alpha = smoothstep(logoStart[i], logoStart[i] + 0.2, gatherP);
        alpha *= smoothstep(0.0, 0.22, gatherP);
      } else if (phase === "hold") {
        alpha = 0.9 + 0.1 * Math.sin(time * 1.9 + (layer.dot ? 1 : 0));
      } else if (phase === "release" || phase === "click") {
        alpha = 1 - smoothstep(0, 0.95, releaseP);
      }
      if (layer.dot && (phase === "hold" || reduced)) {
        alpha *= 0.86 + 0.14 * (reduced ? 0.8 : Math.sin(time * 3.2) * 0.5 + 0.5);
      }
      layer.mesh.material.opacity = clamp01(alpha);
      const breathScale =
        reduced
          ? 1
          : phase === "hold"
          ? 1 + 0.012 * Math.sin(time * 1.9)
          : phase === "gather"
          ? 0.96 + 0.04 * smoothstep(0.15, 0.95, gatherP)
          : 1 + 0.04 * releaseP;
      const dotScale = layer.dot && !reduced && phase === "hold"
        ? 1 + 0.12 * Math.sin(time * 3.2)
        : 1;
      const scale = logoSize * breathScale * dotScale;
      layer.mesh.position.set(center.x, height - center.y, 0.25);
      layer.mesh.scale.set(scale, scale, 1);
      layer.mesh.visible = alpha > 0.004;
    }

    // Beams
    for (let i = 0; i < beams.length; i += 1) {
      const beam = beams[i];
      const spec = beam.spec;
      let progress = 0;
      let alpha = 0;
      if (reduced) {
        progress = 1;
        alpha = spec.aux ? 0.1 : 0.24;
      } else if (phase === "gather") {
        const p = clamp01((gatherP - spec.delay) / Math.max(0.1, 1 - spec.delay));
        progress = p * p * (3 - 2 * p);
        alpha = spec.alpha;
      } else if (phase === "hold") {
        progress = 1;
        alpha = spec.alpha * beamHold;
      } else if (phase === "release" || phase === "click") {
        progress = 1 - smoothstep(0, 0.9, releaseP);
        alpha = spec.alpha * (1 - smoothstep(0.1, 1, releaseP));
      } else {
        progress = 0;
        alpha = 0;
      }
      beam.mat.uniforms.uProgress.value = progress;
      beam.mat.uniforms.uAlpha.value = alpha;
      beam.mat.uniforms.uTime.value = time;
      beam.mesh.visible = alpha > 0.004 && progress > 0.002;
      if (beam.mesh.visible) updateBeamGeometry(beam, center, time);
    }

    // Ambient particles
    const pPos = pGeo.attributes.position.array;
    const pAlpha = pGeo.attributes.aAlpha.array;
    for (let i = 0; i < particles.length; i += 1) {
      const p = particles[i];
      if (!reduced) {
        p.x += p.vx * dt;
        p.y += p.vy * dt;
        if (p.x < -0.02) p.x = 1.02;
        else if (p.x > 1.02) p.x = -0.02;
        if (p.y < -0.02) p.y = 1.02;
        else if (p.y > 1.02) p.y = -0.02;
      }
      pPos[i * 3] = p.x * width;
      pPos[i * 3 + 1] = (1 - p.y) * height;
      pPos[i * 3 + 2] = 0.04;
      const twinkle = reduced ? 0.7 : 0.55 + 0.45 * Math.sin(time * p.speed + p.phase);
      pAlpha[i] = pBaseAlphas[i] * twinkle * (reduced ? 0.65 : 1);
    }
    pGeo.attributes.position.needsUpdate = true;
    pGeo.attributes.aAlpha.needsUpdate = true;
  };

  let last = performance.now();
  let raf = 0;
  const animate = (now) => {
    raf = requestAnimationFrame(animate);
    if (!inView || document.hidden) {
      last = now;
      return;
    }
    const dt = Math.min(0.1, Math.max(0, (now - last) / 1000));
    last = now;
    updateVisuals(dt);
    renderer.render(scene, camera);
  };
  const onMotionChange = (event) => {
    reduced = event.matches;
    staticDirty = true;
    if (reduced) {
      cycle.phase = "hold";
      cycle.elapsed = 0;
    } else {
      enterPhase("gather");
    }
  };
  motionQuery.addEventListener?.("change", onMotionChange);

  resize();
  updateVisuals(0);
  renderer.render(scene, camera);
  raf = requestAnimationFrame(animate);
}

bootHeroBackground();
