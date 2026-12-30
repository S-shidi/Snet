import * as THREE from "./vendor/three/three.module.js";

/* Snet logo geometry: three white path components + green dot.
   The glyph is decomposed into one ring (path 2) and two semicircle-like
   strokes (paths 0 and 1); beams draw the actual SVG shapes by angular sweep
   instead of fading a pre-rendered logo texture. */
const LOGO_PATHS = [
  "M0.25342178 143.31741C-2.5780296 142.68448 -5.1462059 140.91458 -6.709774 138.20639C-9.6741104 133.07202 -7.9123192 126.49692 -2.7779446 123.53259C-2.7590294 123.52167 -2.7400856 123.5108 -2.7211285 123.5L-1.4439793 125.7121C-5.3260651 127.9534 -6.6581573 132.92484 -4.4168396 136.80692C-3.2168312 138.88538 -1.2342319 140.23288 0.94477272 140.69235C0.89010429 141.14902 0.80089569 141.60361 0.6795578 142.05637C0.56341362 142.48984 0.42096901 142.91 0.25221443 143.31693L0.25342178 143.31741Z",
  "M-18.211201 135.67996C-15.375092 136.31061 -12.80196 138.08167 -11.23621 140.79361C-8.2718697 145.92801 -10.03368 152.50308 -15.168037 155.46744C-15.186958 155.47836 -15.205906 155.48923 -15.224857 155.5L-16.50201 153.28793C-12.61993 151.0466 -11.287838 146.07516 -13.52916 142.19308C-14.726967 140.11844 -16.704521 138.77203 -18.878838 138.31018C-18.823986 137.82266 -18.731064 137.33737 -18.601582 136.85416C-18.49369 136.45151 -18.363094 136.06027 -18.209797 135.68054L-18.211201 135.67996Z",
  "M2.6285439 132.70486C6.3339405 139.1228 4.1317101 147.34171 -2.2862396 151.04712C-5.0948792 152.66867 -8.2484283 153.15884 -11.217655 152.65945C-10.647442 151.84338 -10.193951 150.96848 -9.8565674 150.03516C-7.7610245 150.21561 -5.5914574 149.77881 -3.6333828 148.64832C1.4540215 145.71109 3.1996937 139.19611 0.2624855 134.1087C-0.83717155 132.20404 -2.4383278 130.76776 -4.2782936 129.87027C-4.0366497 129.27515 -3.7192822 128.71817 -3.3271942 128.19894C-3.1492271 127.96329 -2.9595051 127.74039 -2.7580166 127.53024C-0.57996368 128.67117 1.3100395 130.42111 2.6285439 132.70486ZM-15.153206 151.35251C-17.367996 150.21393 -19.291885 148.44739 -20.628494 146.13232C-24.3339 139.71436 -22.131668 131.49545 -15.713707 127.79007C-12.875294 126.15134 -9.6846352 125.66806 -6.6879349 126.19397C-7.2689533 127.01135 -7.732132 127.88812 -8.0777779 128.82401C-10.165981 128.6489 -12.326481 129.08664 -14.277115 130.21286C-19.364513 133.15005 -21.110195 139.66501 -18.17297 144.75241C-17.076893 146.65091 -15.482613 148.08401 -13.650188 148.98209C-13.896187 149.60764 -14.224415 150.19171 -14.634315 150.73453C-14.797737 150.95093 -14.971085 151.15656 -15.154327 151.35144L-15.153206 151.35251Z",
];
const LOGO_TX = 33;
const LOGO_TY = -115.5;
const LOGO_DOT = { x: 24.008, y: 23.926, r: 1.9286 };
const TAU = Math.PI * 2;

const GATHER_SECONDS = 3.25;
const BURST_SECONDS = 0.82;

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
  void main() {
    vec2 p = vec2(vUv.x, 1.0 - vUv.y);
    float r = length((p - vec2(0.52, 0.45)) * vec2(uAspect, 1.0));
    vec3 top = vec3(0.0275, 0.0392, 0.0706);
    vec3 bottom = vec3(0.0118, 0.0157, 0.0275);
    vec3 col = mix(top, bottom, smoothstep(0.0, 0.95, r));
    float aura = 1.0 - smoothstep(0.0, 0.42, length((p - uLogo) * vec2(uAspect, 1.0)));
    col += vec3(0.018, 0.038, 0.095) * aura;
    col *= 1.0 - 0.28 * smoothstep(0.72, 1.25, r);
    gl_FragColor = vec4(col, 1.0);
  }
`;
const LOGO_VERT = `
  varying vec2 vUv;
  void main() {
    vUv = uv;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;
const LOGO_FRAG = `
  precision highp float;
  varying vec2 vUv;
  uniform sampler2D uMap;
  uniform float uStart;
  uniform float uSpan;
  uniform float uSweep;
  uniform float uOpacity;
  uniform float uBreath;
  const float TAU = 6.28318530718;
  void main() {
    vec4 tex = texture2D(uMap, vUv);
    if (tex.a < 0.002) discard;
    vec2 local = vec2(vUv.x - 0.5, 0.5 - vUv.y);
    float ang = atan(local.y, local.x);
    float delta = mod(ang - uStart + TAU, TAU);
    float reveal = 0.0;
    if (uSweep > 0.0005) {
      reveal = 1.0 - smoothstep(uSweep - 0.012, uSweep + 0.004, delta);
      if (uSweep >= uSpan - 0.016) reveal = 1.0;
    }
    vec3 col = tex.rgb * tex.a;
    gl_FragColor = vec4(col * reveal * uOpacity * uBreath, 1.0);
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
    float pulsePos = fract(uTime * 0.24 + uSeed);
    float pulse = exp(-pow((vAlong - pulsePos) * 15.0, 2.0)) * 0.9;
    pulse += exp(-pow((vAlong - fract(pulsePos + 0.17)) * 20.0, 2.0)) * 0.4;
    float a = (glow * 0.24 + core * 0.88 + pulse * (glow * 0.5 + core * 0.9)) * reveal * tail * uAlpha;
    vec3 col = mix(vec3(0.30, 0.52, 1.0), vec3(0.84, 0.93, 1.0), core);
    gl_FragColor = vec4(col * a, 1.0);
  }
`;
const PARTICLE_VERT = `
  attribute float aSize;
  attribute float aAlpha;
  attribute vec3 aColor;
  uniform float uPixelRatio;
  varying float vAlpha;
  varying vec3 vColor;
  void main() {
    vAlpha = aAlpha;
    vColor = aColor;
    gl_PointSize = aSize * uPixelRatio;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;
const PARTICLE_FRAG = `
  precision highp float;
  varying float vAlpha;
  varying vec3 vColor;
  void main() {
    vec2 d = gl_PointCoord - vec2(0.5);
    float dist = length(d);
    float core = smoothstep(0.5, 0.0, dist);
    float glow = exp(-dist * dist * 10.0);
    float alpha = (core + glow * 0.65) * vAlpha;
    if (alpha < 0.012) discard;
    gl_FragColor = vec4(vColor * alpha, 1.0);
  }
`;

const LAYER_SPECS = [
  {
    // upper-right semicircle stroke
    start: -Math.PI / 2,
    span: 2.2,
    source: [0.27, -0.08],
    approach: 0.95,
    sweepDur: 1.35,
    seed: 0.17,
  },
  {
    // lower-left semicircle stroke
    start: Math.PI / 2,
    span: 2.16,
    source: [0.76, 1.08],
    approach: 1.05,
    sweepDur: 1.35,
    seed: 0.51,
  },
  {
    // full circular ring
    start: -Math.PI / 2,
    span: TAU,
    source: [0.84, -0.06],
    approach: 1.1,
    sweepDur: 1.7,
    seed: 0.83,
  },
];
const BEAM_APPROACH_SEGS = 24;
const BEAM_ARC_SEGS = 32;
const BEAM_MAX_POINTS = BEAM_APPROACH_SEGS + BEAM_ARC_SEGS + 1;

function clamp01(v) {
  return Math.max(0, Math.min(1, v));
}
function smoothstep(a, b, x) {
  const t = clamp01((x - a) / Math.max(0.0001, b - a));
  return t * t * (3 - 2 * t);
}
function fract(v) {
  return v - Math.floor(v);
}

function sampleLogoPaths() {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("aria-hidden", "true");
  svg.style.cssText =
    "position:absolute;left:-9999px;top:-9999px;width:0;height:0;overflow:hidden;pointer-events:none";
  document.body.appendChild(svg);
  const els = LOGO_PATHS.map((d) => {
    const el = document.createElementNS(ns, "path");
    el.setAttribute("d", d);
    svg.appendChild(el);
    return el;
  });
  const result = els.map((el) => {
    const pts = [];
    let len = 0;
    try {
      len = el.getTotalLength();
    } catch (e) {
      len = 0;
    }
    if (len > 0) {
      for (let i = 0; i <= 40; i += 1) {
        const p = el.getPointAtLength((len * i) / 40);
        pts.push({
          x: (p.x + LOGO_TX - 24) / 48,
          y: (p.y + LOGO_TY - 24) / 48,
        });
      }
    } else {
      pts.push({ x: 0, y: 0 });
    }
    return pts;
  });
  document.body.removeChild(svg);
  return result;
}

function buildRadiusLookup(points, startAngle, span) {
  const bins = 64;
  const sum = new Float32Array(bins);
  const count = new Float32Array(bins);
  for (let i = 0; i < points.length; i += 1) {
    const p = points[i];
    let delta = Math.atan2(p.y, p.x) - startAngle;
    delta = ((delta % TAU) + TAU) % TAU;
    if (span < TAU - 0.05 && delta > span + 0.08) continue;
    const idx = Math.max(0, Math.min(bins - 1, Math.floor((delta / span) * (bins - 1))));
    sum[idx] += Math.hypot(p.x, p.y);
    count[idx] += 1;
  }
  const values = new Float32Array(bins);
  let last = -1;
  for (let i = 0; i < bins; i += 1) {
    if (count[i] > 0) {
      values[i] = sum[i] / count[i];
      last = i;
    } else {
      values[i] = last >= 0 ? values[last] : 0;
    }
  }
  let next = -1;
  for (let i = bins - 1; i >= 0; i -= 1) {
    if (count[i] > 0) next = values[i];
    else if (next >= 0) values[i] = values[i] > 0 ? (values[i] + next) * 0.5 : next;
  }
  return values;
}
function radiusAt(lookup, delta, span) {
  const bins = lookup.length;
  const pos = Math.max(0, Math.min(bins - 1, (delta / span) * (bins - 1)));
  const i0 = Math.floor(pos);
  const i1 = Math.min(bins - 1, i0 + 1);
  const f = pos - i0;
  return lookup[i0] * (1 - f) + lookup[i1] * f;
}
function createHeadGlowTexture() {
  const c = document.createElement("canvas");
  c.width = c.height = 64;
  const g = c.getContext("2d");
  const grd = g.createRadialGradient(32, 32, 0, 32, 32, 32);
  grd.addColorStop(0, "rgba(235,244,255,1)");
  grd.addColorStop(0.2, "rgba(170,210,255,0.9)");
  grd.addColorStop(0.5, "rgba(80,140,255,0.35)");
  grd.addColorStop(1, "rgba(30,75,200,0)");
  g.fillStyle = grd;
  g.fillRect(0, 0, 64, 64);
  return c;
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
      g.shadowBlur = 20;
      g.fillStyle = "#a9c8ff";
      g.fill(path);
      g.shadowBlur = 8;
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
  dg.shadowBlur = 24;
  dg.fillStyle = "#3db86e";
  dg.beginPath();
  dg.arc(dx, dy, dr, 0, TAU);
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
  dg.arc(dx, dy, dr, 0, TAU);
  dg.fill();

  return {
    paths: LOGO_PATHS.map(layerForPath),
    dot: dotCanvas,
  };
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
  let time = 0;
  let phase = "gather";
  let phaseTime = 0;

  const bgMaterial = new THREE.ShaderMaterial({
    uniforms: {
      uAspect: { value: 1 },
      uLogo: { value: new THREE.Vector2(0.6, 0.45) },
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

  const sample = sampleLogoPaths();
  const layerLookups = LAYER_SPECS.map((spec, index) =>
    buildRadiusLookup(sample[index], spec.start, spec.span)
  );
  const headGlowTexture = new THREE.CanvasTexture(createHeadGlowTexture());
  const layerCanvases = createLogoLayers();
  const layerTextures = layerCanvases.paths.map((c) => new THREE.CanvasTexture(c));
  const dotTexture = new THREE.CanvasTexture(layerCanvases.dot);

  const logoLayers = LAYER_SPECS.map((spec, index) => {
    const mat = new THREE.ShaderMaterial({
      uniforms: {
        uMap: { value: layerTextures[index] },
        uStart: { value: spec.start },
        uSpan: { value: spec.span },
        uSweep: { value: 0 },
        uOpacity: { value: 1 },
        uBreath: { value: 1 },
      },
      vertexShader: LOGO_VERT,
      fragmentShader: LOGO_FRAG,
      transparent: true,
      depthTest: false,
      depthWrite: false,
      blending: THREE.AdditiveBlending,
    });
    const mesh = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), mat);
    mesh.position.z = 0.25;
    mesh.renderOrder = 3;
    mesh.frustumCulled = false;
    scene.add(mesh);
    return { mesh, mat, spec };
  });

  const dotMaterial = new THREE.MeshBasicMaterial({
    map: dotTexture,
    transparent: true,
    opacity: 0,
    blending: THREE.AdditiveBlending,
    depthTest: false,
    depthWrite: false,
  });
  const dotMesh = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), dotMaterial);
  dotMesh.position.z = 0.26;
  dotMesh.renderOrder = 4;
  dotMesh.frustumCulled = false;
  scene.add(dotMesh);

  const beams = LAYER_SPECS.map((spec, layerIndex) => {
    const pointCount = BEAM_MAX_POINTS;
    const positions = new Float32Array(pointCount * 2 * 3);
    const across = new Float32Array(pointCount * 2);
    const along = new Float32Array(pointCount * 2);
    const indices = [];
    for (let i = 0; i < pointCount; i += 1) {
      across[i * 2] = 0;
      across[i * 2 + 1] = 1;
      if (i < pointCount - 1) {
        const a = i * 2;
        indices.push(a, a + 1, a + 2, a + 1, a + 3, a + 2);
      }
    }
    const geo = new THREE.BufferGeometry();
    geo.setAttribute("position", new THREE.BufferAttribute(positions, 3).setUsage(THREE.DynamicDrawUsage));
    geo.setAttribute("aAcross", new THREE.BufferAttribute(across, 1));
    geo.setAttribute("aAlong", new THREE.BufferAttribute(along, 1).setUsage(THREE.DynamicDrawUsage));
    geo.setIndex(indices);
    geo.setDrawRange(0, 0);
    const mat = new THREE.ShaderMaterial({
      uniforms: {
        uProgress: { value: 1 },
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
    const headMat = new THREE.SpriteMaterial({
      map: headGlowTexture,
      color: 0xdbeaff,
      transparent: true,
      opacity: 0,
      blending: THREE.AdditiveBlending,
      depthTest: false,
      depthWrite: false,
    });
    const head = new THREE.Sprite(headMat);
    head.position.z = 0.3;
    head.renderOrder = 4;
    head.visible = false;
    scene.add(head);
    return { spec, layerIndex, lookup: layerLookups[layerIndex], mesh, geo, mat, head };
  });

  /* Ambient particles */
  const ambientCount = reduced ? 44 : isMobile ? 56 : 150;
  const aPositions = new Float32Array(ambientCount * 3);
  const aSizes = new Float32Array(ambientCount);
  const aAlphas = new Float32Array(ambientCount);
  const aColors = new Float32Array(ambientCount * 3);
  const ambient = [];
  for (let i = 0; i < ambientCount; i += 1) {
    const p = {
      x: Math.random(),
      y: Math.random(),
      vx: (Math.random() - 0.5) * 0.012,
      vy: (Math.random() - 0.5) * 0.008,
      size: 1.4 + Math.random() * 2.0,
      alpha: 0.16 + Math.random() * 0.3,
      phase: Math.random() * TAU,
      speed: 0.4 + Math.random() * 1.0,
    };
    ambient.push(p);
    aSizes[i] = p.size;
    aColors[i * 3] = 0.55;
    aColors[i * 3 + 1] = 0.72;
    aColors[i * 3 + 2] = 1.0;
  }
  const ambientGeo = new THREE.BufferGeometry();
  ambientGeo.setAttribute("position", new THREE.BufferAttribute(aPositions, 3).setUsage(THREE.DynamicDrawUsage));
  ambientGeo.setAttribute("aSize", new THREE.BufferAttribute(aSizes, 1));
  ambientGeo.setAttribute("aAlpha", new THREE.BufferAttribute(aAlphas, 1).setUsage(THREE.DynamicDrawUsage));
  ambientGeo.setAttribute("aColor", new THREE.BufferAttribute(aColors, 3));
  const particleMaterial = () =>
    new THREE.ShaderMaterial({
      uniforms: { uPixelRatio: { value: 1 } },
      vertexShader: PARTICLE_VERT,
      fragmentShader: PARTICLE_FRAG,
      transparent: true,
      depthTest: false,
      depthWrite: false,
      blending: THREE.AdditiveBlending,
    });
  const ambientMat = particleMaterial();
  const ambientPoints = new THREE.Points(ambientGeo, ambientMat);
  ambientPoints.frustumCulled = false;
  ambientPoints.renderOrder = 1;
  scene.add(ambientPoints);

  /* Green dot particles */
  const greenCount = isMobile ? 36 : 56;
  const gPositions = new Float32Array(greenCount * 3);
  const gSizes = new Float32Array(greenCount);
  const gAlphas = new Float32Array(greenCount);
  const gColors = new Float32Array(greenCount * 3);
  const greenParticles = [];
  for (let i = 0; i < greenCount; i += 1) {
    greenParticles.push({
      angle: Math.random() * TAU,
      radius: 0.32 + Math.random() * 0.36,
      delay: Math.random() * 0.65,
      turns: 0.55 + Math.random() * 0.9,
      size: 2.4 + Math.random() * 2.6,
      phase: Math.random() * 0.25,
    });
    gSizes[i] = 2.4 + Math.random() * 2.6;
    gColors[i * 3] = 0.32;
    gColors[i * 3 + 1] = 0.92;
    gColors[i * 3 + 2] = 0.56;
  }
  const greenGeo = new THREE.BufferGeometry();
  greenGeo.setAttribute("position", new THREE.BufferAttribute(gPositions, 3).setUsage(THREE.DynamicDrawUsage));
  greenGeo.setAttribute("aSize", new THREE.BufferAttribute(gSizes, 1));
  greenGeo.setAttribute("aAlpha", new THREE.BufferAttribute(gAlphas, 1).setUsage(THREE.DynamicDrawUsage));
  greenGeo.setAttribute("aColor", new THREE.BufferAttribute(gColors, 3));
  const greenMat = particleMaterial();
  const greenPoints = new THREE.Points(greenGeo, greenMat);
  greenPoints.frustumCulled = false;
  greenPoints.renderOrder = 4;
  scene.add(greenPoints);

  /* Burst particles */
  const burstCount = reduced ? 0 : isMobile ? 110 : 220;
  const bPositions = new Float32Array(Math.max(1, burstCount) * 3);
  const bSizes = new Float32Array(Math.max(1, burstCount));
  const bAlphas = new Float32Array(Math.max(1, burstCount));
  const bColors = new Float32Array(Math.max(1, burstCount) * 3);
  const burstParticles = [];
  for (let i = 0; i < burstCount; i += 1) {
    burstParticles.push({
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      life: 0,
      maxLife: 1,
      size: 2,
      green: false,
    });
  }
  const burstGeo = new THREE.BufferGeometry();
  burstGeo.setAttribute("position", new THREE.BufferAttribute(bPositions, 3).setUsage(THREE.DynamicDrawUsage));
  burstGeo.setAttribute("aSize", new THREE.BufferAttribute(bSizes, 1).setUsage(THREE.DynamicDrawUsage));
  burstGeo.setAttribute("aAlpha", new THREE.BufferAttribute(bAlphas, 1).setUsage(THREE.DynamicDrawUsage));
  burstGeo.setAttribute("aColor", new THREE.BufferAttribute(bColors, 3).setUsage(THREE.DynamicDrawUsage));
  const burstMat = particleMaterial();
  const burstPoints = new THREE.Points(burstGeo, burstMat);
  burstPoints.frustumCulled = false;
  burstPoints.renderOrder = 5;
  burstPoints.visible = false;
  scene.add(burstPoints);

  const pointer = {
    x: 0,
    y: 0,
    active: false,
    touchDown: false,
    inside: false,
  };
  const focus = { x: 0, y: 0, tx: 0, ty: 0 };
  let focusInit = false;

  const getAnchor = () => ({
    x: width * (isMobile ? 0.5 : 0.6),
    y: height * (isMobile ? 0.46 : 0.45),
  });
  const clampFocus = (x, y) => {
    const mx = logoSize * 0.34;
    const my = logoSize * 0.37;
    return {
      x: Math.max(mx, Math.min(width - mx, x)),
      y: Math.max(my, Math.min(height - my, y)),
    };
  };
  const setFocusTarget = (x, y) => {
    const c = clampFocus(x, y);
    focus.tx = c.x;
    focus.ty = c.y;
  };
  const resetFocusTarget = () => {
    const a = getAnchor();
    setFocusTarget(a.x, a.y);
  };

  const spawnBurst = (center) => {
    if (reduced || !burstCount) return;
    burstPoints.visible = true;
    for (let i = 0; i < burstCount; i += 1) {
      const p = burstParticles[i];
      const isGreen = i % 6 === 0;
      let x;
      let y;
      if (isGreen) {
        const ang = Math.random() * TAU;
        const r = logoSize * 0.03 + Math.random() * logoSize * 0.035;
        x = center.x + Math.cos(ang) * r;
        y = center.y + Math.sin(ang) * r;
      } else {
        const path = sample[i % sample.length];
        const pt = path[Math.floor(Math.random() * path.length)];
        x = center.x + pt.x * logoSize;
        y = center.y + pt.y * logoSize;
      }
      const dx = x - center.x;
      const dy = y - center.y;
      const len = Math.hypot(dx, dy) || 1;
      const speed = logoSize * (0.45 + Math.random() * 1.15);
      const swirl = (Math.random() - 0.5) * 0.35;
      p.x = x;
      p.y = y;
      p.vx = (dx / len) * speed + (-dy / len) * speed * swirl;
      p.vy = (dy / len) * speed + (dx / len) * speed * swirl;
      p.maxLife = 0.58 + Math.random() * 0.45;
      p.life = p.maxLife;
      p.size = 2.6 + Math.random() * 3.6;
      p.green = isGreen;
    }
  };

  const startGather = () => {
    phase = "gather";
    phaseTime = 0;
    burstPoints.visible = false;
    dotMaterial.opacity = 0;
  };
  const triggerBurst = (clientX, clientY) => {
    if (reduced) return;
    if (typeof clientX === "number") {
      const rect = canvas.getBoundingClientRect();
      const x = clientX - rect.left;
      const y = clientY - rect.top;
      if (x >= 0 && x <= rect.width && y >= 0 && y <= rect.height) {
        setFocusTarget(x, y);
      }
    }
    phase = "burst";
    phaseTime = 0;
    spawnBurst(focus);
  };

  const onPointerMove = (e) => {
    if (e.pointerType === "touch" && !pointer.touchDown) return;
    const rect = canvas.getBoundingClientRect();
    const x = e.clientX - rect.left;
    const y = e.clientY - rect.top;
    if (x >= 0 && x <= rect.width && y >= 0 && y <= rect.height) {
      pointer.x = x;
      pointer.y = y;
      pointer.active = true;
      pointer.inside = true;
      setFocusTarget(x, y);
    } else {
      pointer.active = false;
      if (pointer.inside && phase !== "burst") {
        pointer.inside = false;
        resetFocusTarget();
      }
    }
  };
  const onPointerDown = (e) => {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    if (
      e.target &&
      e.target.closest &&
      e.target.closest("a, button, input, textarea, select, [role='button']")
    )
      return;
    const rect = canvas.getBoundingClientRect();
    const x = e.clientX - rect.left;
    const y = e.clientY - rect.top;
    if (x < 0 || x > rect.width || y < 0 || y > rect.height) return;
    if (e.pointerType === "touch") pointer.touchDown = true;
    pointer.x = x;
    pointer.y = y;
    pointer.active = true;
    pointer.inside = true;
    setFocusTarget(x, y);
    triggerBurst(e.clientX, e.clientY);
  };
  const onPointerUp = (e) => {
    if (e.pointerType === "touch") {
      pointer.touchDown = false;
      pointer.active = false;
      pointer.inside = false;
      resetFocusTarget();
    }
  };
  const onLeave = () => {
    pointer.active = false;
    pointer.inside = false;
    if (phase !== "burst") resetFocusTarget();
  };
  window.addEventListener("pointermove", onPointerMove, { passive: true });
  window.addEventListener("pointerdown", onPointerDown, { passive: true });
  window.addEventListener("pointerup", onPointerUp, { passive: true });
  window.addEventListener("pointercancel", onPointerUp, { passive: true });
  window.addEventListener("blur", onLeave);
  document.documentElement.addEventListener("mouseleave", onLeave);

  const updateBeam = (beam, center, nowTime, elapsed) => {
    const spec = beam.spec;
    let alpha = 0;
    if (!reduced && phase === "gather") {
      if (elapsed < spec.approach) {
        const apRaw = clamp01(elapsed / spec.approach);
        alpha = smoothstep(0, 0.12, apRaw);
      } else {
        const end = spec.approach + spec.sweepDur;
        alpha = elapsed <= end ? 1 : 1 - smoothstep(0, 0.45, elapsed - end);
      }
    }
    if (alpha <= 0.004 || elapsed <= 0.001) {
      beam.mesh.visible = false;
      beam.head.visible = false;
      return;
    }

    const sx = spec.source[0] * width;
    const sy = spec.source[1] * height;
    const r0 = radiusAt(beam.lookup, 0, spec.span);
    const tx = center.x + Math.cos(spec.start) * r0 * logoSize;
    const ty = center.y + Math.sin(spec.start) * r0 * logoSize;
    const dx = tx - sx;
    const dy = ty - sy;
    const len = Math.hypot(dx, dy) || 1;
    const wobble = Math.sin(nowTime * 0.55 + spec.seed) * 0.018;
    const bow = (0.08 + wobble) * len;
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

    const ap = clamp01(elapsed / spec.approach);
    const apEase = smoothstep(0, 1, ap);
    const pts = [];
    const approachCount = Math.max(1, Math.ceil(BEAM_APPROACH_SEGS * Math.max(0.02, apEase)));
    for (let i = 0; i <= approachCount; i += 1) {
      const t = (apEase * i) / approachCount;
      const mt = 1 - t;
      pts.push({
        x: mt * mt * mt * p0x + 3 * mt * mt * t * p1x + 3 * mt * t * t * p2x + t * t * t * p3x,
        y: mt * mt * mt * p0y + 3 * mt * mt * t * p1y + 3 * mt * t * t * p2y + t * t * t * p3y,
      });
    }
    if (elapsed >= spec.approach) {
      const sweepE = smoothstep(0, 1, clamp01((elapsed - spec.approach) / spec.sweepDur));
      if (sweepE > 0.0005) {
        const totalDelta = spec.span * sweepE;
        const arcCount = Math.min(
          BEAM_ARC_SEGS,
          Math.max(1, Math.ceil(BEAM_ARC_SEGS * sweepE))
        );
        for (let i = 1; i <= arcCount; i += 1) {
          const delta = (totalDelta * i) / arcCount;
          const rr = radiusAt(beam.lookup, delta, spec.span);
          const ang = spec.start + delta;
          pts.push({
            x: center.x + Math.cos(ang) * rr * logoSize,
            y: center.y + Math.sin(ang) * rr * logoSize,
          });
        }
      }
    }
    const n = Math.min(pts.length, BEAM_MAX_POINTS);
    if (n < 2) {
      beam.mesh.visible = false;
      beam.head.visible = false;
      return;
    }

    const pos = beam.geo.attributes.position.array;
    const along = beam.geo.attributes.aAlong.array;
    const half = isMobile ? 8 : 12;
    for (let i = 0; i < n; i += 1) {
      const prev = pts[Math.max(0, i - 1)];
      const next = pts[Math.min(n - 1, i + 1)];
      const dxT = next.x - prev.x;
      const dyT = next.y - prev.y;
      const dLen = Math.hypot(dxT, dyT) || 1;
      const perpX = -dyT / dLen;
      const perpY = dxT / dLen;
      const x = pts[i].x;
      const y = pts[i].y;
      const idx = i * 2 * 3;
      pos[idx] = x + perpX * half;
      pos[idx + 1] = height - (y + perpY * half);
      pos[idx + 2] = 0.12;
      pos[idx + 3] = x - perpX * half;
      pos[idx + 4] = height - (y - perpY * half);
      pos[idx + 5] = 0.12;
      const t = i / (n - 1);
      along[i * 2] = t;
      along[i * 2 + 1] = t;
    }
    beam.geo.attributes.position.needsUpdate = true;
    beam.geo.attributes.aAlong.needsUpdate = true;
    beam.geo.setDrawRange(0, (n - 1) * 6);
    beam.mesh.visible = true;
    beam.mat.uniforms.uProgress.value = 1;
    beam.mat.uniforms.uAlpha.value = alpha * 0.95;
    beam.mat.uniforms.uTime.value = nowTime;

    const headPt = pts[n - 1];
    const hs = isMobile ? 30 : 48;
    beam.head.position.set(headPt.x, height - headPt.y, 0.3);
    beam.head.scale.set(hs, hs, 1);
    beam.head.material.opacity = alpha * 0.95;
    beam.head.visible = true;
  };

  const resize = () => {
    const parent = canvas.parentElement;
    const nw = Math.max(1, parent?.clientWidth || canvas.clientWidth || window.innerWidth);
    const nh = Math.max(1, parent?.clientHeight || canvas.clientHeight || window.innerHeight);
    width = nw;
    height = nh;
    isMobile = window.innerWidth < 768;
    logoSize = Math.max(140, Math.min(isMobile ? width * 0.58 : width * 0.255, height * 0.42, 360));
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
    ambientMat.uniforms.uPixelRatio.value = dpr;
    greenMat.uniforms.uPixelRatio.value = dpr;
    burstMat.uniforms.uPixelRatio.value = dpr;
    if (!focusInit) {
      const a = getAnchor();
      focus.x = focus.tx = a.x;
      focus.y = focus.ty = a.y;
      focusInit = true;
    }
    if (pointer.active) {
      setFocusTarget(pointer.x, pointer.y);
    } else {
      resetFocusTarget();
    }
    if (reduced) staticDirty = true;
  };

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

  let staticDirty = true;
  let last = performance.now();

  const updateVisuals = (dt) => {
    const activeReduced = reduced;
    if (!activeReduced) {
      time += dt;
      phaseTime += dt;
      if (phase === "gather" && phaseTime >= GATHER_SECONDS) {
        phase = "hold";
        phaseTime = 0;
      } else if (phase === "burst" && phaseTime >= BURST_SECONDS) {
        startGather();
      }
    } else if (!staticDirty) {
      return;
    } else {
      staticDirty = false;
    }

    const ease = 1 - Math.exp(-dt * 9);
    if (!activeReduced) {
      focus.x += (focus.tx - focus.x) * ease;
      focus.y += (focus.ty - focus.y) * ease;
    } else {
      const a = getAnchor();
      focus.x = focus.tx = a.x;
      focus.y = focus.ty = a.y;
    }
    const center = { x: focus.x, y: focus.y };
    bgMaterial.uniforms.uLogo.value.set(center.x / width, center.y / height);

    const isBurst = activeReduced ? false : phase === "burst";
    const burstP = isBurst ? clamp01(phaseTime / BURST_SECONDS) : 0;
    const logoOpacity = activeReduced ? 1 : isBurst ? 1 - smoothstep(0, 0.16, phaseTime) : 1;
    const breath =
      activeReduced ? 1 : phase === "hold" ? 1 + 0.07 * Math.sin(time * 1.7) : 1;

    for (let i = 0; i < logoLayers.length; i += 1) {
      const layer = logoLayers[i];
      const spec = layer.spec;
      let sweep = 0;
      if (activeReduced) {
        sweep = spec.span;
      } else if (phase === "gather") {
        const t = clamp01((phaseTime - spec.approach) / spec.sweepDur);
        sweep = smoothstep(0, 1, t) * spec.span;
      } else if (phase === "hold") {
        sweep = spec.span;
      } else if (phase === "burst") {
        sweep = spec.span;
      }
      const scale = logoSize * (activeReduced ? 1 : phase === "hold" ? 1 + 0.008 * Math.sin(time * 1.7) : 1);
      layer.mesh.position.set(center.x, height - center.y, 0.25);
      layer.mesh.scale.set(scale, scale, 1);
      layer.mat.uniforms.uSweep.value = sweep;
      layer.mat.uniforms.uOpacity.value = logoOpacity;
      layer.mat.uniforms.uBreath.value = breath;
      layer.mesh.visible = logoOpacity > 0.003;
    }

    let dotOpacity = 0;
    if (activeReduced) {
      dotOpacity = 1;
    } else if (phase === "gather") {
      dotOpacity = smoothstep(2.45, 2.85, phaseTime);
    } else if (phase === "hold") {
      dotOpacity = 1;
    } else if (phase === "burst") {
      dotOpacity = 1 - smoothstep(0, 0.12, phaseTime);
    }
    const dotScale = logoSize * (1 + (phase === "hold" && !activeReduced ? 0.09 * Math.sin(time * 2.8) : 0));
    dotMesh.position.set(center.x, height - center.y, 0.26);
    dotMesh.scale.set(dotScale, dotScale, 1);
    dotMaterial.opacity = clamp01(dotOpacity * (activeReduced ? 0.95 : 0.9 + 0.1 * Math.sin(time * 2.8)));
    dotMesh.visible = dotOpacity > 0.003;

    // Beams: approach then continue along the glyph contour as the carving head
    for (let i = 0; i < beams.length; i += 1) {
      updateBeam(beams[i], center, time, phaseTime);
    }

    // Green dot particles
    let greenVisible = false;
    if (!activeReduced && (phase === "gather" || phase === "burst")) {
      const gp = greenGeo.attributes.position.array;
      const ga = greenGeo.attributes.aAlpha.array;
      for (let i = 0; i < greenParticles.length; i += 1) {
        const p = greenParticles[i];
        let local = 1;
        if (phase === "gather") {
          const span = 1.7;
          local = clamp01((phaseTime - 0.9 - p.delay * 0.4) / span);
        } else {
          local = clamp01(burstP + (i / greenParticles.length) * 0.25);
        }
        const e = 1 - Math.pow(1 - local, 2.2);
        const ang = p.angle + e * p.turns * TAU;
        const radius = logoSize * p.radius * (1 - e);
        const px = center.x + Math.cos(ang) * radius;
        const py = center.y + Math.sin(ang) * radius;
        gp[i * 3] = px;
        gp[i * 3 + 1] = height - py;
        gp[i * 3 + 2] = 0.2;
        if (phase === "gather") {
          ga[i] = smoothstep(0, 0.16, local) * (1 - smoothstep(0.82, 1, local)) * 0.9;
        } else {
          ga[i] = (1 - e) * 0.6;
        }
        if (ga[i] > 0.01) greenVisible = true;
      }
      greenGeo.attributes.position.needsUpdate = true;
      greenGeo.attributes.aAlpha.needsUpdate = true;
    }
    greenPoints.visible = greenVisible;
    if (!greenVisible) {
      const ga = greenGeo.attributes.aAlpha.array;
      for (let i = 0; i < ga.length; i += 1) ga[i] = 0;
      greenGeo.attributes.aAlpha.needsUpdate = true;
    }

    // Burst particles
    if (!activeReduced && burstPoints.visible) {
      const bp = burstGeo.attributes.position.array;
      const ba = burstGeo.attributes.aAlpha.array;
      const bs = burstGeo.attributes.aSize.array;
      const bc = burstGeo.attributes.aColor.array;
      let anyVisible = false;
      for (let i = 0; i < burstParticles.length; i += 1) {
        const p = burstParticles[i];
        if (p.life > 0) {
          p.life -= dt;
          p.x += p.vx * dt;
          p.y += p.vy * dt;
          p.vx *= 0.985;
          p.vy *= 0.985;
          const f = Math.max(0, p.life / p.maxLife);
          ba[i] = Math.pow(f, 1.35);
          bs[i] = p.size * (0.7 + 0.5 * f);
          bp[i * 3] = p.x;
          bp[i * 3 + 1] = height - p.y;
          bp[i * 3 + 2] = 0.3;
          bc[i * 3] = p.green ? 0.32 : 0.72;
          bc[i * 3 + 1] = p.green ? 0.92 : 0.86;
          bc[i * 3 + 2] = p.green ? 0.56 : 1.0;
          if (ba[i] > 0.01) anyVisible = true;
        } else {
          ba[i] = 0;
        }
      }
      burstGeo.attributes.position.needsUpdate = true;
      burstGeo.attributes.aAlpha.needsUpdate = true;
      burstGeo.attributes.aSize.needsUpdate = true;
      burstGeo.attributes.aColor.needsUpdate = true;
      burstPoints.visible = anyVisible;
    }

    // Ambient particles update
    const ap = ambientGeo.attributes.position.array;
    const aa = ambientGeo.attributes.aAlpha.array;
    for (let i = 0; i < ambient.length; i += 1) {
      const p = ambient[i];
      if (!activeReduced) {
        p.x += p.vx * dt;
        p.y += p.vy * dt;
        if (p.x < -0.02) p.x = 1.02;
        else if (p.x > 1.02) p.x = -0.02;
        if (p.y < -0.02) p.y = 1.02;
        else if (p.y > 1.02) p.y = -0.02;
      }
      ap[i * 3] = p.x * width;
      ap[i * 3 + 1] = (1 - p.y) * height;
      ap[i * 3 + 2] = 0.04;
      const tw = activeReduced ? 0.7 : 0.55 + 0.45 * Math.sin(time * p.speed + p.phase);
      aa[i] = p.alpha * tw * (activeReduced ? 0.65 : 1);
    }
    ambientGeo.attributes.position.needsUpdate = true;
    ambientGeo.attributes.aAlpha.needsUpdate = true;
  };

  const animate = (now) => {
    requestAnimationFrame(animate);
    if (!inView || document.hidden) {
      last = now;
      return;
    }
    const dt = Math.min(0.1, Math.max(0, (now - last) / 1000));
    last = now;
    const wasDirty = staticDirty;
    updateVisuals(dt);
    if (!reduced || wasDirty) renderer.render(scene, camera);
  };

  const onMotionChange = (event) => {
    reduced = event.matches;
    staticDirty = true;
    if (reduced) {
      phase = "hold";
      phaseTime = 0;
    } else {
      startGather();
      const a = getAnchor();
      focus.x = focus.tx = a.x;
      focus.y = focus.ty = a.y;
    }
  };
  motionQuery.addEventListener?.("change", onMotionChange);
  window.addEventListener("resize", resize);
  if (canvas.parentElement && "ResizeObserver" in window) {
    new ResizeObserver(resize).observe(canvas.parentElement);
  }

  resize();
  updateVisuals(0);
  renderer.render(scene, camera);
  requestAnimationFrame(animate);
}

bootHeroBackground();
