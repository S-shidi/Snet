import * as THREE from "./vendor/three/three.module.js";

/* Snet hero — water-like convergence background.
   Three soft liquid currents feed a noise-revealed SDF of the exact Snet
   glyph, shading it as a transparent water droplet with refraction. */
const LOGO_PATHS = [
  "M0.25342178 143.31741C-2.5780296 142.68448 -5.1462059 140.91458 -6.709774 138.20639C-9.6741104 133.07202 -7.9123192 126.49692 -2.7779446 123.53259C-2.7590294 123.52167 -2.7400856 123.5108 -2.7211285 123.5L-1.4439793 125.7121C-5.3260651 127.9534 -6.6581573 132.92484 -4.4168396 136.80692C-3.2168312 138.88538 -1.2342319 140.23288 0.94477272 140.69235C0.89010429 141.14902 0.80089569 141.60361 0.6795578 142.05637C0.56341362 142.48984 0.42096901 142.91 0.25221443 143.31693L0.25342178 143.31741Z",
  "M-18.211201 135.67996C-15.375092 136.31061 -12.80196 138.08167 -11.23621 140.79361C-8.2718697 145.92801 -10.03368 152.50308 -15.168037 155.46744C-15.186958 155.47836 -15.205906 155.48923 -15.224857 155.5L-16.50201 153.28793C-12.61993 151.0466 -11.287838 146.07516 -13.52916 142.19308C-14.726967 140.11844 -16.704521 138.77203 -18.878838 138.31018C-18.823986 137.82266 -18.731064 137.33737 -18.601582 136.85416C-18.49369 136.45151 -18.363094 136.06027 -18.209797 135.68054L-18.211201 135.67996Z",
  "M2.6285439 132.70486C6.3339405 139.1228 4.1317101 147.34171 -2.2862396 151.04712C-5.0948792 152.66867 -8.2484283 153.15884 -11.217655 152.65945C-10.647442 151.84338 -10.193951 150.96848 -9.8565674 150.03516C-7.7610245 150.21561 -5.5914574 149.77881 -3.6333828 148.64832C1.4540215 145.71109 3.1996937 139.19611 0.2624855 134.1087C-0.83717155 132.20404 -2.4383278 130.76776 -4.2782936 129.87027C-4.0366497 129.27515 -3.7192822 128.71817 -3.3271942 128.19894C-3.1492271 127.96329 -2.9595051 127.74039 -2.7580166 127.53024C-0.57996368 128.67117 1.3100395 130.42111 2.6285439 132.70486ZM-15.153206 151.35251C-17.367996 150.21393 -19.291885 148.44739 -20.628494 146.13232C-24.3339 139.71436 -22.131668 131.49545 -15.713707 127.79007C-12.875294 126.15134 -9.6846352 125.66806 -6.6879349 126.19397C-7.2689533 127.01135 -7.732132 127.88812 -8.0777779 128.82401C-10.165981 128.6489 -12.326481 129.08664 -14.277115 130.21286C-19.364513 133.15005 -21.110195 139.66501 -18.17297 144.75241C-17.076893 146.65091 -15.482613 148.08401 -13.650188 148.98209C-13.896187 149.60764 -14.224415 150.19171 -14.634315 150.73453C-14.797737 150.95093 -14.971085 151.15656 -15.154327 151.35144L-15.153206 151.35251Z",
];
const LOGO_TX = 33;
const LOGO_TY = -115.5;
const LOGO_DOT = { x: 24.008, y: 23.926, r: 1.9286 };
const TAU = Math.PI * 2;
const SDF_SIZE = 512;
const SDF_RANGE = 10;

const GATHER_SECONDS = 3.4;
const BURST_SECONDS = 0.95;
const STREAM_SEGMENTS = 30;

const STREAMS = [
  { source: [0.4, -0.06], target: { x: -0.12, y: -0.18 }, bend: 0.12, seed: 0.2, width: 1.25 },
  { source: [1.03, 0.22], target: { x: 0.16, y: -0.04 }, bend: 0.1, seed: 0.55, width: 1.0 },
  { source: [0.78, 1.08], target: { x: 0.02, y: 0.22 }, bend: 0.13, seed: 0.86, width: 1.15 },
];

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
    float r = length((p - vec2(0.54, 0.46)) * vec2(uAspect, 1.0));
    vec3 top = vec3(0.0275, 0.0392, 0.0706);
    vec3 bottom = vec3(0.0118, 0.0157, 0.0275);
    vec3 col = mix(top, bottom, smoothstep(0.0, 0.95, r));
    float aura = 1.0 - smoothstep(0.0, 0.42, length((p - uLogo) * vec2(uAspect, 1.0)));
    col += vec3(0.018, 0.038, 0.095) * aura;
    col *= 1.0 - 0.28 * smoothstep(0.72, 1.25, r);
    gl_FragColor = vec4(col, 1.0);
  }
`;
const STREAM_VERT = `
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
const STREAM_FRAG = `
  precision highp float;
  uniform float uProgress;
  uniform float uAlpha;
  uniform float uTime;
  uniform float uSeed;
  varying float vAcross;
  varying float vAlong;
  void main() {
    float d = abs(vAcross * 2.0 - 1.0);
    float wide = exp(-d * d * 3.0);
    float core = exp(-d * d * 11.0);
    float head = smoothstep(0.0, 0.36, uProgress - vAlong);
    float tail = smoothstep(0.0, 0.18, vAlong);
    float flow = 0.68 + 0.32 * sin(vAlong * 8.0 - uTime * 1.15 + uSeed * 6.28318);
    float a = (wide * 0.12 + core * 0.07) * head * tail * flow * uAlpha;
    vec3 col = mix(vec3(0.16, 0.34, 0.82), vec3(0.62, 0.78, 1.0), core);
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
const POST_VERT = `
  varying vec2 vUv;
  void main() {
    vUv = uv;
    gl_Position = vec4(position.xy, 0.0, 1.0);
  }
`;
const POST_FRAG = `
  precision highp float;
  varying vec2 vUv;
  uniform sampler2D uScene;
  uniform sampler2D uSdf;
  uniform vec2 uResolution;
  uniform vec2 uCenter;
  uniform float uLogoSize;
  uniform float uSdfTexel;
  uniform float uSdfRange;
  uniform float uTime;
  uniform float uReveal;
  uniform float uDotReveal;
  uniform float uDotScale;
  uniform float uRipple;

  float hash(vec2 p) {
    return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453123);
  }
  float vnoise(vec2 p) {
    vec2 i = floor(p);
    vec2 f = fract(p);
    f = f * f * (3.0 - 2.0 * f);
    float a = hash(i);
    float b = hash(i + vec2(1.0, 0.0));
    float c = hash(i + vec2(0.0, 1.0));
    float d = hash(i + vec2(1.0, 1.0));
    return mix(mix(a, b, f.x), mix(c, d, f.x), f.y);
  }
  float fbm(vec2 p) {
    float v = 0.0;
    float a = 0.5;
    for (int i = 0; i < 3; i++) {
      v += a * vnoise(p);
      p = p * 2.03 + vec2(17.1, 9.2);
      a *= 0.5;
    }
    return v;
  }
  float sdfAt(vec2 uv) {
    return (texture2D(uSdf, clamp(uv, 0.0, 1.0)).r * 2.0 - 1.0) * uSdfRange;
  }
  void main() {
    vec3 col = texture2D(uScene, vUv).rgb;
    vec2 px = vec2(vUv.x * uResolution.x, (1.0 - vUv.y) * uResolution.y);
    float rev = clamp(uReveal, 0.0, 1.0);
    float eRev = smoothstep(0.0, 1.0, rev);
    float breathe = 1.0 + 0.004 * sin(uTime * 1.1) * eRev;
    float displaySize = uLogoSize * breathe;
    vec2 p = (px - uCenter) / displaySize;
    vec2 luv = p + 0.5;
    float inBox = step(0.0, luv.x) * step(luv.x, 1.0) * step(0.0, luv.y) * step(luv.y, 1.0);

    float dist = sdfAt(luv);
    float st = uSdfTexel * 2.2;
    float dR = sdfAt(luv + vec2(st, 0.0));
    float dL = sdfAt(luv - vec2(st, 0.0));
    float dD = sdfAt(luv + vec2(0.0, st));
    float dU = sdfAt(luv - vec2(0.0, st));
    vec2 g = vec2(dR - dL, dD - dU);
    float gl = length(g);
    vec2 gn = gl > 0.0001 ? g / gl : vec2(0.0);

    float n1 = fbm(p * 5.2 + vec2(uTime * 0.06, -uTime * 0.045));
    float n2 = fbm(p * 10.5 + vec2(-uTime * 0.045, uTime * 0.055) + 7.3);
    float noise = n1 * 0.64 + n2 * 0.36;
    float threshold = mix(4.5, -0.25, eRev);
    float softness = mix(1.4, 0.7, eRev);
    float noiseAmp = mix(6.0, 0.0, eRev * eRev);
    float field = dist + (noise - 0.5) * noiseAmp;
    float shape = smoothstep(threshold, threshold + softness, field) * inBox;

    // Rounded water-tube profile derived from the signed distance field.
    float depth = clamp(dist / 1.55, 0.0, 1.0);
    float nz = sqrt(max(0.0, 1.0 - (1.0 - depth) * (1.0 - depth)));
    vec3 N = normalize(vec3(-gn * (1.0 - depth), nz + 0.06));
    vec3 L = normalize(vec3(-0.4 + 0.1 * sin(uTime * 0.3), -0.6, 0.7));
    vec3 Hv = normalize(L + vec3(0.0, 0.0, 1.0));
    float ndl = max(dot(N, L), 0.0);
    float ndh = max(dot(N, Hv), 0.0);
    float spec = pow(ndh, 30.0) * 0.85 + pow(ndh, 7.0) * 0.12;
    float rim = pow(1.0 - clamp(N.z, 0.0, 1.0), 1.6);
    float facing = 0.5 + 0.5 * ndl;
    float bounceD = max(dot(N, normalize(vec3(0.45, 0.72, 0.45))), 0.0);

    vec2 refrLocal = -gn * (0.018 + 0.05 * (1.0 - depth));
    vec2 uvOff = vec2(refrLocal.x * uLogoSize / uResolution.x,
                      -refrLocal.y * uLogoSize / uResolution.y);
    vec3 refr = texture2D(uScene, clamp(vUv + uvOff, 0.001, 0.999)).rgb;

    vec3 water = refr * vec3(0.86, 0.95, 1.1) * (0.72 + 0.28 * facing);
    water += vec3(0.16, 0.27, 0.50) * (0.18 + 0.24 * facing) * (0.32 + 0.68 * depth);
    water += vec3(0.66, 0.82, 1.0) * rim * (0.36 + 0.40 * facing) * 0.95;
    water += vec3(0.35, 0.55, 0.95) * (pow(bounceD, 18.0) * 0.22 + pow(bounceD, 4.0) * 0.05) * (1.0 - ndl);
    water += vec3(0.94, 0.98, 1.0) * spec;
    float sweep = sin(uTime * 0.28 - (p.x * 1.5 + p.y) * 3.2);
    float glint = smoothstep(0.82, 1.0, sweep) * (0.35 + 0.65 * rim);
    water += vec3(0.72, 0.86, 1.0) * glint * 0.2;

    float halo = smoothstep(threshold - 1.0, threshold, field) * exp(-max(-dist, 0.0) * 1.3);
    col += vec3(0.10, 0.25, 0.58) * halo * smoothstep(0.04, 0.14, eRev) * 0.22 * inBox;
    col = mix(col, water, shape * 0.86);

    // Green water bead
    float dotM = smoothstep(0.0, 1.0, uDotReveal);
    if (dotM > 0.002) {
      vec2 dotCenter = vec2((24.008 - 24.0) / 48.0, (23.926 - 24.0) / 48.0);
      float dotR = (1.9286 / 48.0) * uDotScale * mix(0.3, 1.0, dotM);
      vec2 q = (p - dotCenter) / dotR;
      float ql = length(q);
      float dPixel = (1.0 - ql) * dotR * uLogoSize;
      float bead = smoothstep(0.0, 1.6, dPixel) * dotM * inBox;
      vec2 qn = ql > 0.0001 ? q / ql : vec2(0.0);
      vec2 offDot = vec2(qn.x, -qn.y) * 0.014 * (1.0 - clamp(ql, 0.0, 1.0))
        * uLogoSize / uResolution;
      vec3 refrG = texture2D(uScene, clamp(vUv + offDot, 0.001, 0.999)).rgb;
      vec3 Nd = normalize(vec3(q.x, q.y, sqrt(max(0.0, 1.0 - ql * ql)) + 0.08));
      float dndl = max(dot(Nd, L), 0.0);
      float dndh = max(dot(Nd, Hv), 0.0);
      float dspec = pow(dndh, 38.0) * 0.95 + pow(dndh, 8.0) * 0.12;
      float drim = pow(1.0 - clamp(Nd.z, 0.0, 1.0), 1.9);
      vec3 green = refrG * vec3(0.62, 1.0, 0.76) * (0.55 + 0.28 * dndl);
      green += vec3(0.05, 0.26, 0.13) * (0.55 + 0.45 * (1.0 - ql));
      green += vec3(0.42, 1.0, 0.66) * drim * 0.5;
      green += vec3(0.96, 1.0, 0.97) * dspec;
      col = mix(col, green, bead * 0.88);
      float beadHalo = exp(-max(ql - 1.0, 0.0) * 4.5) * dotM * 0.14 * inBox;
      col += vec3(0.06, 0.32, 0.15) * beadHalo;
    }

    // Click ripple
    if (uRipple >= 0.0) {
      float rp = clamp(uRipple, 0.0, 1.0);
      float rr = length(p);
      for (int i = 0; i < 3; i++) {
        float fi = float(i);
        float rad = 0.2 + rp * 1.05 + fi * 0.16;
        float ring = smoothstep(0.022, 0.0, abs(rr - rad));
        col += vec3(0.28, 0.52, 1.0) * ring * (1.0 - rp) * 0.34 / (1.0 + fi * 0.7);
      }
    }
    col += (hash(gl_FragCoord.xy + fract(uTime) * 31.0) - 0.5) / 255.0;
    gl_FragColor = vec4(col, 1.0);
  }
`;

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

function createGlyphSdfTexture() {
  const size = SDF_SIZE;
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = size;
  const g = canvas.getContext("2d", { willReadFrequently: true });
  const s = size / 48;
  try {
    const mx = new DOMMatrix([s, 0, 0, s, LOGO_TX * s, LOGO_TY * s]);
    g.fillStyle = "#ffffff";
    for (const d of LOGO_PATHS) {
      const p = new Path2D();
      p.addPath(new Path2D(d), mx);
      g.fill(p);
    }
  } catch (e) {
    g.setTransform(s, 0, 0, s, LOGO_TX * s, LOGO_TY * s);
    g.fillStyle = "#ffffff";
    for (const d of LOGO_PATHS) g.fill(new Path2D(d));
  }
  const img = g.getImageData(0, 0, size, size).data;
  const n = size * size;
  const mask = new Uint8Array(n);
  for (let i = 0; i < n; i += 1) mask[i] = img[i * 4 + 3] > 127 ? 1 : 0;

  const INF = 1e6;
  const chamfer = (zeroInside) => {
    const d = new Float32Array(n);
    for (let i = 0; i < n; i += 1) {
      d[i] = (mask[i] === 1) === zeroInside ? 0 : INF;
    }
    for (let y = 0; y < size; y += 1) {
      for (let x = 0; x < size; x += 1) {
        const idx = y * size + x;
        let v = d[idx];
        if (v === 0) continue;
        if (x > 0) v = Math.min(v, d[idx - 1] + 1);
        if (y > 0) {
          v = Math.min(v, d[idx - size] + 1);
          if (x > 0) v = Math.min(v, d[idx - size - 1] + 1.41421356);
          if (x < size - 1) v = Math.min(v, d[idx - size + 1] + 1.41421356);
        }
        d[idx] = v;
      }
    }
    for (let y = size - 1; y >= 0; y -= 1) {
      for (let x = size - 1; x >= 0; x -= 1) {
        const idx = y * size + x;
        let v = d[idx];
        if (v === 0) continue;
        if (x < size - 1) v = Math.min(v, d[idx + 1] + 1);
        if (y < size - 1) {
          v = Math.min(v, d[idx + size] + 1);
          if (x < size - 1) v = Math.min(v, d[idx + size + 1] + 1.41421356);
          if (x > 0) v = Math.min(v, d[idx + size - 1] + 1.41421356);
        }
        d[idx] = v;
      }
    }
    return d;
  };
  const dInside = chamfer(false);
  const dOut = chamfer(true);
  const unit = 48 / size;
  const signed = new Float32Array(n);
  for (let i = 0; i < n; i += 1) {
    signed[i] = (mask[i] ? dInside[i] : -dOut[i]) * unit;
  }
  // Light separable blur keeps the reconstructed normals smooth.
  const blurPass = (src) => {
    const tmp = new Float32Array(n);
    const out = new Float32Array(n);
    for (let y = 0; y < size; y += 1) {
      const row = y * size;
      for (let x = 0; x < size; x += 1) {
        const l = src[row + (x > 0 ? x - 1 : 0)];
        const r = src[row + (x < size - 1 ? x + 1 : size - 1)];
        tmp[row + x] = (l + 2 * src[row + x] + r) * 0.25;
      }
    }
    for (let y = 0; y < size; y += 1) {
      const up = (y > 0 ? y - 1 : 0) * size;
      const dn = (y < size - 1 ? y + 1 : size - 1) * size;
      const mid = y * size;
      for (let x = 0; x < size; x += 1) {
        out[mid + x] = (tmp[up + x] + 2 * tmp[mid + x] + tmp[dn + x]) * 0.25;
      }
    }
    return out;
  };
  let smooth = signed;
  for (let pass = 0; pass < 3; pass += 1) smooth = blurPass(smooth);
  const data = new Uint8Array(n * 4);
  for (let i = 0; i < n; i += 1) {
    const enc = Math.round(
      clamp01((Math.max(-SDF_RANGE, Math.min(SDF_RANGE, smooth[i])) / SDF_RANGE) * 0.5 + 0.5) * 255
    );
    data[i * 4] = enc;
    data[i * 4 + 1] = enc;
    data[i * 4 + 2] = enc;
    data[i * 4 + 3] = 255;
  }
  const tex = new THREE.DataTexture(data, size, size, THREE.RGBAFormat);
  tex.minFilter = THREE.LinearFilter;
  tex.magFilter = THREE.LinearFilter;
  tex.generateMipmaps = false;
  tex.flipY = false;
  tex.needsUpdate = true;
  return tex;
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
  const postScene = new THREE.Scene();
  const postCamera = new THREE.OrthographicCamera(-1, 1, 1, -1, 0, 1);
  const renderTarget = new THREE.WebGLRenderTarget(1, 1, {
    depthBuffer: false,
    stencilBuffer: false,
  });
  renderTarget.texture.minFilter = THREE.LinearFilter;
  renderTarget.texture.magFilter = THREE.LinearFilter;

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
  const sdfTexture = createGlyphSdfTexture();

  /* Soft water streams */
  const streams = STREAMS.map((spec) => {
    const count = STREAM_SEGMENTS + 1;
    const positions = new Float32Array(count * 2 * 3);
    const across = new Float32Array(count * 2);
    const along = new Float32Array(count * 2);
    const indices = [];
    for (let i = 0; i < count; i += 1) {
      across[i * 2] = 0;
      across[i * 2 + 1] = 1;
      along[i * 2] = i / STREAM_SEGMENTS;
      along[i * 2 + 1] = i / STREAM_SEGMENTS;
      if (i < STREAM_SEGMENTS) {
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
      vertexShader: STREAM_VERT,
      fragmentShader: STREAM_FRAG,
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

  /* Green converging particles */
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

  /* Burst droplets */
  const burstCount = reduced ? 0 : isMobile ? 90 : 170;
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
      size: 2.4,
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

  /* Final water compositing pass */
  const postMaterial = new THREE.ShaderMaterial({
    uniforms: {
      uScene: { value: renderTarget.texture },
      uSdf: { value: sdfTexture },
      uResolution: { value: new THREE.Vector2(1, 1) },
      uCenter: { value: new THREE.Vector2(0, 0) },
      uLogoSize: { value: 240 },
      uSdfTexel: { value: 1 / SDF_SIZE },
      uSdfRange: { value: SDF_RANGE },
      uTime: { value: 0 },
      uReveal: { value: 0 },
      uDotReveal: { value: 0 },
      uDotScale: { value: 1 },
      uRipple: { value: -1 },
    },
    vertexShader: POST_VERT,
    fragmentShader: POST_FRAG,
    depthTest: false,
    depthWrite: false,
  });
  const postQuad = new THREE.Mesh(new THREE.PlaneGeometry(2, 2), postMaterial);
  postQuad.frustumCulled = false;
  postScene.add(postQuad);

  const pointer = { x: 0, y: 0, active: false, touchDown: false, inside: false };
  const focus = { x: 0, y: 0, tx: 0, ty: 0 };
  let focusInit = false;

  const getAnchor = () => ({
    x: width * (isMobile ? 0.5 : 0.565),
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
      const speed = logoSize * (0.4 + Math.random() * 0.9);
      const swirl = (Math.random() - 0.5) * 0.3;
      p.x = x;
      p.y = y;
      p.vx = (dx / len) * speed + (-dy / len) * speed * swirl;
      p.vy = (dy / len) * speed + (dx / len) * speed * swirl;
      p.maxLife = 0.6 + Math.random() * 0.45;
      p.life = p.maxLife;
      p.size = 2.6 + Math.random() * 3.6;
      p.green = isGreen;
    }
  };
  const startGather = () => {
    phase = "gather";
    phaseTime = 0;
    burstPoints.visible = false;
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

  const updateStream = (stream, center, nowTime, elapsed) => {
    const spec = stream.spec;
    let progress = 0;
    let alpha = 0;
    if (!reduced && phase === "gather") {
      progress = smoothstep(0, 1, clamp01((elapsed - 0.05) / 1.75));
      alpha =
        smoothstep(0, 0.45, elapsed) *
        (1 - smoothstep(2.6, 3.3, elapsed)) *
        0.9;
    }
    stream.mat.uniforms.uProgress.value = progress;
    stream.mat.uniforms.uAlpha.value = alpha;
    stream.mat.uniforms.uTime.value = nowTime;
    stream.mesh.visible = alpha > 0.004 && progress > 0.002;
    if (!stream.mesh.visible) return;

    const sx = spec.source[0] * width;
    const sy = spec.source[1] * height;
    const tx = center.x + spec.target.x * logoSize;
    const ty = center.y + spec.target.y * logoSize;
    const dx = tx - sx;
    const dy = ty - sy;
    const len = Math.hypot(dx, dy) || 1;
    const wobble = Math.sin(nowTime * 0.5 + spec.seed * 4.0) * 0.03;
    const bow = (spec.bend + wobble) * len;
    const nx = -dy / len;
    const ny = dx / len;
    const p0x = sx;
    const p0y = sy;
    const p1x = sx + dx * 0.34 + nx * bow;
    const p1y = sy + dy * 0.34 + ny * bow;
    const p2x = sx + dx * 0.68 + nx * bow * 0.6;
    const p2y = sy + dy * 0.68 + ny * bow * 0.6;
    const p3x = tx;
    const p3y = ty;
    const pos = stream.geo.attributes.position.array;
    const baseHalf = isMobile ? 20 : 32;
    const waveAmp = logoSize * (isMobile ? 0.07 : 0.1);
    for (let i = 0; i <= STREAM_SEGMENTS; i += 1) {
      const t = i / STREAM_SEGMENTS;
      const mt = 1 - t;
      let x = mt * mt * mt * p0x + 3 * mt * mt * t * p1x + 3 * mt * t * t * p2x + t * t * t * p3x;
      let y = mt * mt * mt * p0y + 3 * mt * mt * t * p1y + 3 * mt * t * t * p2y + t * t * t * p3y;
      const txD = 3 * mt * mt * (p1x - p0x) + 6 * mt * t * (p2x - p1x) + 3 * t * t * (p3x - p2x);
      const tyD = 3 * mt * mt * (p1y - p0y) + 6 * mt * t * (p2y - p1y) + 3 * t * t * (p3y - p2y);
      const dLen = Math.hypot(txD, tyD) || 1;
      const perpX = -tyD / dLen;
      const perpY = txD / dLen;
      const wave =
        Math.sin(t * Math.PI * 2.0 + nowTime * 0.65 + spec.seed * 6.0) *
        Math.sin(t * Math.PI) *
        waveAmp;
      x += perpX * wave;
      y += perpY * wave;
      const widthMod = 0.7 + 0.3 * Math.sin(t * 7.0 + nowTime * 0.55 + spec.seed * 5.0);
      const taper = 0.6 + 0.4 * Math.sin(t * Math.PI);
      const hw = baseHalf * spec.width * widthMod * taper;
      const idx = i * 2 * 3;
      pos[idx] = x + perpX * hw;
      pos[idx + 1] = height - (y + perpY * hw);
      pos[idx + 2] = 0.12;
      pos[idx + 3] = x - perpX * hw;
      pos[idx + 4] = height - (y - perpY * hw);
      pos[idx + 5] = 0.12;
    }
    stream.geo.attributes.position.needsUpdate = true;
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
    const targetPixels = isMobile ? 620000 : 1600000;
    const raw = width * height * baseDpr * baseDpr;
    const dpr = Math.max(0.75, baseDpr * Math.min(1, Math.sqrt(targetPixels / raw)));
    renderer.setPixelRatio(dpr);
    renderer.setSize(width, height, false);
    renderTarget.setSize(
      Math.max(1, Math.round(width * dpr)),
      Math.max(1, Math.round(height * dpr))
    );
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
    postMaterial.uniforms.uResolution.value.set(width, height);
    postMaterial.uniforms.uLogoSize.value = logoSize;
    if (!focusInit) {
      const a = getAnchor();
      focus.x = focus.tx = a.x;
      focus.y = focus.ty = a.y;
      focusInit = true;
    }
    if (pointer.active) setFocusTarget(pointer.x, pointer.y);
    else resetFocusTarget();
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

    const ease = 1 - Math.exp(-dt * 8.5);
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

    for (let i = 0; i < streams.length; i += 1) {
      updateStream(streams[i], center, time, phaseTime);
    }

    let reveal = 1;
    let dotReveal = 1;
    let ripple = -1;
    if (!activeReduced) {
      if (phase === "gather") {
        reveal = smoothstep(0.15, 2.85, phaseTime);
        dotReveal = smoothstep(2.35, 2.9, phaseTime);
      } else if (phase === "hold") {
        reveal = 1;
        dotReveal = 1;
      } else if (phase === "burst") {
        reveal = 1 - smoothstep(0, 0.38, phaseTime);
        dotReveal = 1 - smoothstep(0, 0.26, phaseTime);
        ripple = clamp01(phaseTime / BURST_SECONDS);
      }
    }
    const dotScale = 1 + (phase === "hold" && !activeReduced ? 0.035 * Math.sin(time * 2.8) : 0);
    postMaterial.uniforms.uCenter.value.set(center.x, center.y);
    postMaterial.uniforms.uTime.value = time;
    postMaterial.uniforms.uReveal.value = reveal;
    postMaterial.uniforms.uDotReveal.value = dotReveal;
    postMaterial.uniforms.uDotScale.value = dotScale;
    postMaterial.uniforms.uRipple.value = ripple;

    // Green converging particles
    let greenVisible = false;
    if (!activeReduced && (phase === "gather" || phase === "burst")) {
      const gp = greenGeo.attributes.position.array;
      const ga = greenGeo.attributes.aAlpha.array;
      const burstP = phase === "burst" ? clamp01(phaseTime / BURST_SECONDS) : 0;
      for (let i = 0; i < greenParticles.length; i += 1) {
        const p = greenParticles[i];
        let local = 1;
        if (phase === "gather") {
          local = clamp01((phaseTime - 0.9 - p.delay * 0.4) / 1.7);
        } else {
          local = clamp01(burstP + (i / greenParticles.length) * 0.25);
        }
        const e = 1 - Math.pow(1 - local, 2.2);
        const ang = p.angle + e * p.turns * TAU;
        const radius = logoSize * p.radius * (1 - e);
        gp[i * 3] = center.x + Math.cos(ang) * radius;
        gp[i * 3 + 1] = height - (center.y + Math.sin(ang) * radius);
        gp[i * 3 + 2] = 0.2;
        if (phase === "gather") {
          ga[i] = smoothstep(0, 0.16, local) * (1 - smoothstep(0.82, 1, local)) * 0.9;
        } else {
          ga[i] = (1 - e) * 0.55;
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

    // Burst droplets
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
          p.vx *= 0.984;
          p.vy *= 0.984;
          const f = Math.max(0, p.life / p.maxLife);
          ba[i] = Math.pow(f, 1.3);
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

    // Ambient particles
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

  const renderFrame = () => {
    renderer.setRenderTarget(renderTarget);
    renderer.render(scene, camera);
    renderer.setRenderTarget(null);
    renderer.render(postScene, postCamera);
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
    if (!reduced || wasDirty) renderFrame();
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
  renderFrame();
  requestAnimationFrame(animate);
}

bootHeroBackground();
