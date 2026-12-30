import * as THREE from "./vendor/three/three.module.js";

/* Snet hero — liquid water convergence.
   Four clear water streams flow in and enter the four disconnected strokes
   of the exact Snet glyph; a geodesic arrival map floods each stroke from
   its own inlet so the logo is formed by the arriving water itself. The
   streams and the finished glyph share one transparent water shader
   (refraction, dispersion, Fresnel meniscus, caustic crescent). */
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
const ARRIVAL_SIZE = 256;
const ARRIVAL_RANGE = 4.2;
const ARRIVAL_SENTINEL = 4.1;

const GATHER_SECONDS = 6.15;
const BURST_SECONDS = 0.95;
const STREAM_SEGMENTS = 44;

/* Three main currents: the top one forks into two rivulets near the glyph
   so all four disconnected strokes receive water. */
const STREAMS = [
  { group: "top", forkS: 0.58, source: [0.64, -0.07], anchor: [16.2, 9.6], arrive: 1.7, finish: 5.35, width: 0.86, seed: 0.17, bend: 0.1, branchBend: 0.1 },
  { group: "top", forkS: 0.58, source: [0.64, -0.07], anchor: [27.6, 7.4], arrive: 1.7, finish: 5.35, width: 0.86, seed: 0.43, bend: 0.1, branchBend: -0.08 },
  { group: "right", forkS: 0, source: [1.04, 0.22], anchor: [38.8, 24.5], arrive: 1.82, finish: 5.42, width: 1.15, seed: 0.71, bend: 0.12, branchBend: 0 },
  { group: "bottom", forkS: 0, source: [0.78, 1.08], anchor: [19.4, 41.2], arrive: 1.92, finish: 5.62, width: 1.2, seed: 0.89, bend: 0.12, branchBend: 0 },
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
  uniform float uTime;
  float bhash(vec2 p) {
    return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453123);
  }
  float bnoise(vec2 p) {
    vec2 i = floor(p);
    vec2 f = fract(p);
    f = f * f * (3.0 - 2.0 * f);
    return mix(mix(bhash(i), bhash(i + vec2(1.0, 0.0)), f.x),
               mix(bhash(i + vec2(0.0, 1.0)), bhash(i + vec2(1.0, 1.0)), f.x), f.y);
  }
  void main() {
    vec2 p = vec2(vUv.x, 1.0 - vUv.y);
    float r = length((p - vec2(0.54, 0.46)) * vec2(uAspect, 1.0));
    vec3 top = vec3(0.0275, 0.0392, 0.0706);
    vec3 bottom = vec3(0.0118, 0.0157, 0.0275);
    vec3 col = mix(top, bottom, smoothstep(0.0, 0.95, r));
    float aura = 1.0 - smoothstep(0.0, 0.42, length((p - uLogo) * vec2(uAspect, 1.0)));
    // Slow large-scale light pools give the water something to refract.
    float pool = bnoise(p * vec2(uAspect, 1.0) * 5.0 + vec2(uTime * 0.03, -uTime * 0.02));
    col += vec3(0.012, 0.022, 0.046) * aura * (0.72 + 0.56 * pool);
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
  uniform float uAlpha;
  uniform float uTime;
  uniform float uSeed;
  varying float vAcross;
  varying float vAlong;
  void main() {
    float d = abs(vAcross * 2.0 - 1.0);
    float prof = exp(-d * d * 3.2) * (1.0 - smoothstep(0.82, 1.0, d));
    float tail = smoothstep(0.0, 0.1, vAlong);
    float flow = 0.84 + 0.16 * sin(vAlong * 7.0 - uTime * 0.82 + uSeed * 6.28318);
    float c = prof * tail * flow * uAlpha;
    // Tiny dither keeps the 8-bit liquid field from contouring.
    float dth = fract(sin(dot(gl_FragCoord.xy, vec2(12.9898, 78.233))) * 43758.5453);
    c = max(0.0, c + (dth - 0.5) / 255.0);
    gl_FragColor = vec4(vec3(c), 1.0);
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
  uniform sampler2D uArrival;
  uniform sampler2D uLiquid;
  uniform vec2 uResolution;
  uniform vec2 uCenter;
  uniform float uLogoSize;
  uniform float uSdfTexel;
  uniform float uSdfRange;
  uniform vec2 uArrivalTexel;
  uniform float uArrivalRange;
  uniform vec2 uLiquidTexel;
  uniform float uTime;
  uniform float uGatherTime;
  uniform float uGlyphFade;
  uniform float uDotReveal;
  uniform float uDotScale;
  uniform float uRipple;
  uniform vec2 uEndpoints[4];
  uniform float uEndTimes[4];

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
  float arrivalAt(vec2 uv) {
    return texture2D(uArrival, clamp(uv, 0.0, 1.0)).r * uArrivalRange;
  }

  // Shared soft, dim water shading for the streams and the glyph.
  // No silhouette rim line: the body is defined by gentle transparency,
  // broad low-intensity highlights and soft internal caustics.
  vec3 liquidColor(vec2 uv, vec2 p, float depth, vec2 inward, float flowSeed, float streamMix) {
    float d = clamp(depth, 0.0, 1.0);
    float zc = 1.0 - pow(1.0 - d, 2.0);
    float hc = sqrt(max(0.0, 1.0 - zc * zc));
    float wa = (fbm(p * 5.0 + vec2(uTime * 0.07, -uTime * 0.05)) - 0.5) * 0.75;
    float cw = cos(wa);
    float sw = sin(wa);
    inward = vec2(inward.x * cw - inward.y * sw, inward.x * sw + inward.y * cw);
    vec3 N = normalize(vec3(-inward * hc, zc + 0.06));
    vec3 L = normalize(vec3(-0.42 + 0.06 * sin(uTime * 0.2), -0.58, 0.70));
    vec3 Hv = normalize(L + vec3(0.0, 0.0, 1.0));
    float ndl = max(dot(N, L), 0.0);
    float ndh = max(dot(N, Hv), 0.0);
    float invZ = 1.0 - clamp(N.z, 0.0, 1.0);
    float soft = pow(invZ, 1.6);

    float nFlow = fbm(p * 4.8 + vec2(uTime * 0.04, -uTime * 0.06));
    float glintPatch = smoothstep(0.22, 0.72, nFlow);
    float local = mix(0.5 + 0.7 * nFlow, 0.65 + 0.4 * nFlow, streamMix);

    vec2 outN = -inward;
    float offAmt = 0.016 + 0.08 * (1.0 - d);
    vec2 off = vec2(outN.x * offAmt * uLogoSize / uResolution.x,
                    -outN.y * offAmt * uLogoSize / uResolution.y);
    vec3 refr;
    refr.r = texture2D(uScene, clamp(uv + off * 0.8, 0.001, 0.999)).r;
    refr.g = texture2D(uScene, clamp(uv + off, 0.001, 0.999)).g;
    refr.b = texture2D(uScene, clamp(uv + off * 1.22, 0.001, 0.999)).b;

    vec3 col = refr * vec3(0.96, 0.99, 1.03);
    col += vec3(0.004, 0.008, 0.016) * (0.08 + 0.24 * d) * (1.0 - streamMix * 0.2);

    // Very soft inner volume gradient instead of a crisp edge line.
    col += vec3(0.42, 0.58, 0.85) * soft * 0.078 * mix(1.0, 0.7, streamMix);

    // Broad, low-intensity localized highlights.
    float specSoft = pow(ndh, 7.0) * 0.065 + pow(ndh, 16.0) * 0.13 * glintPatch;
    float specSpark = pow(ndh, 44.0) * 0.34 * (0.3 + 0.7 * glintPatch);
    col += vec3(0.92, 0.96, 1.0) * (specSoft + specSpark) * mix(1.0, 0.65, streamMix);

    // Soft caustic lobe inside the water.
    vec2 Lxy = normalize(vec2(-0.42, -0.58));
    float side = max(dot(inward, Lxy), 0.0);
    float band = exp(-pow((d - 0.5) * 2.2, 2.0));
    float shim = 0.7 + 0.3 * sin(flowSeed * 6.0 + uTime * 0.75 + d * 4.0);
    col += vec3(0.42, 0.58, 0.85) * (side * side) * band * 0.40 * shim
      * mix(1.0, 0.35, streamMix) * (0.5 + 0.5 * local);

    // Slow, faint caustic filaments in the interior.
    float cweb = smoothstep(0.72, 0.9, vnoise(p * 8.0 + vec2(uTime * 0.1, -uTime * 0.07)));
    float cband = smoothstep(0.15, 0.55, d) * (1.0 - smoothstep(0.75, 1.0, d));
    col += vec3(0.26, 0.42, 0.72) * cweb * cband * 0.085 * mix(1.0, 0.4, streamMix);

    float bounceD = max(dot(N, normalize(vec3(0.40, 0.66, 0.50))), 0.0);
    col += vec3(0.32, 0.5, 0.86) * pow(bounceD, 9.0) * 0.035 * mix(1.0, 0.5, streamMix);

    float sweep = sin(uTime * 0.22 - (p.x * 1.5 + p.y) * 3.4);
    float glint = smoothstep(0.88, 1.0, sweep) * (0.3 + 0.7 * soft);
    col += vec3(0.85, 0.93, 1.0) * glint * 0.13;

    return col;
  }

  void main() {
    vec3 col = texture2D(uScene, vUv).rgb;
    vec2 px = vec2(vUv.x * uResolution.x, (1.0 - vUv.y) * uResolution.y);
    float breathe = 1.0 + 0.003 * sin(uTime * 0.8);
    float displaySize = uLogoSize * breathe;
    vec2 p = (px - uCenter) / displaySize;
    vec2 luv = p + 0.5;

    // ---------- Streams rendered as a liquid coverage field ----------
    float streamM = clamp(texture2D(uLiquid, vUv).r, 0.0, 1.0);
    if (streamM > 0.012) {
      vec2 lt = uLiquidTexel * 4.5;
      float mR = clamp(texture2D(uLiquid, vUv + vec2(lt.x, 0.0)).r, 0.0, 1.0);
      float mL = clamp(texture2D(uLiquid, vUv - vec2(lt.x, 0.0)).r, 0.0, 1.0);
      float mUp = clamp(texture2D(uLiquid, vUv + vec2(0.0, lt.y)).r, 0.0, 1.0);
      float mDn = clamp(texture2D(uLiquid, vUv - vec2(0.0, lt.y)).r, 0.0, 1.0);
      float mSoft = (streamM * 2.0 + mR + mL + mUp + mDn) / 6.0;
      vec2 sgu = vec2(mR - mL, mUp - mDn);
      float sgl = length(sgu);
      vec2 sgn = sgl > 0.00002 ? vec2(sgu.x, -sgu.y) / sgl : vec2(0.0);
      float sBody = smoothstep(0.03, 0.28, mSoft);
      float sDepth = clamp((mSoft - 0.05) / 0.68, 0.0, 1.0);
      vec3 sWater = liquidColor(vUv, p, sDepth, sgn, mSoft * 4.0 + p.x, 1.0);
      col = mix(col, sWater, sBody * 0.76);
    }

    // ---------- Glyph formed by geodesic flooding ----------
    vec2 wob = vec2(
      sin(p.y * 12.0 + uTime * 0.9) + 0.55 * sin(p.x * 8.5 - uTime * 0.75),
      cos(p.x * 11.0 - uTime * 0.85) + 0.55 * cos(p.y * 8.0 + uTime * 0.65)
    ) * 0.0042;
    vec2 lw = luv + wob;
    float inBox = step(0.0, lw.x) * step(lw.x, 1.0) * step(0.0, lw.y) * step(lw.y, 1.0);
    float dist = sdfAt(lw);
    float st = uSdfTexel * 2.2;
    float dR = sdfAt(lw + vec2(st, 0.0));
    float dL = sdfAt(lw - vec2(st, 0.0));
    float dD = sdfAt(lw + vec2(0.0, st));
    float dU = sdfAt(lw - vec2(0.0, st));
    vec2 g = vec2(dR - dL, dD - dU);
    float gl = length(g);
    vec2 gn = gl > 0.0001 ? g / gl : vec2(0.0);

    float arr = arrivalAt(lw);
    float xTime = uGatherTime - arr;
    float fn = fbm(p * 6.2 + vec2(0.05 * uTime, -0.035 * uTime));
    float wetRaw = smoothstep(-0.24, 0.24, xTime + (fn - 0.5) * 0.42);
    float edgeMask = smoothstep(-0.24, 0.38, dist) * inBox;
    float fade = clamp(uGlyphFade, 0.0, 1.0);
    float wet = wetRaw * edgeMask * fade;

    if (wet > 0.003) {
      float depth = clamp(dist / 1.55, 0.0, 1.0);
      vec3 gWater = liquidColor(vUv, p, depth, gn, p.x * 3.0 + p.y * 2.0, 0.0);
      col = mix(col, gWater, wet * 0.81);
      float front = wetRaw * (1.0 - wetRaw) * 4.0 * edgeMask * fade;
      col += vec3(0.46, 0.66, 0.95) * front * 0.13 * (0.35 + 0.65 * depth);
    }

    // A very faint halo around the wetted region.
    if (fade > 0.01) {
      float haloGate = smoothstep(0.4, 0.9, wetRaw * fade);
      float haloDist = exp(-max(-dist, 0.0) * 1.25) * (1.0 - smoothstep(0.0, 1.9, dist));
      col += vec3(0.10, 0.22, 0.5) * haloGate * haloDist * 0.075 * inBox;
    }

    // Tiny endpoint ripple where each stroke's final drop is absorbed.
    for (int i = 0; i < 4; i++) {
      float et = uGatherTime - uEndTimes[i];
      if (et > 0.0 && et < 0.85) {
        vec2 dd = p - uEndpoints[i];
        float rr = length(dd);
        float rad = 0.015 + et * 0.12;
        float ring = smoothstep(0.02, 0.0, abs(rr - rad));
        float rfade = 1.0 - smoothstep(0.2, 0.85, et);
        col += vec3(0.46, 0.64, 0.95) * ring * rfade * 0.09;
      }
    }

    // ---------- Green water bead ----------
    float dotM = smoothstep(0.0, 1.0, uDotReveal);
    if (dotM > 0.002) {
      vec2 dotCenter = vec2((24.008 - 24.0) / 48.0, (23.926 - 24.0) / 48.0);
      float dotR = (1.9286 / 48.0) * uDotScale * mix(0.3, 1.0, dotM);
      vec2 q = (p - dotCenter) / dotR;
      float ql = length(q);
      float dPixel = (1.0 - ql) * dotR * uLogoSize;
      float bead = smoothstep(0.0, 1.6, dPixel) * dotM * inBox;
      if (bead > 0.003) {
        vec2 qn = ql > 0.0001 ? q / ql : vec2(0.0);
        vec3 L = normalize(vec3(-0.42 + 0.06 * sin(uTime * 0.2), -0.58, 0.70));
        vec3 Hv = normalize(L + vec3(0.0, 0.0, 1.0));
        vec3 Nd = normalize(vec3(q.x, q.y, sqrt(max(0.0, 1.0 - ql * ql)) + 0.08));
        float dndl = max(dot(Nd, L), 0.0);
        float dndh = max(dot(Nd, Hv), 0.0);
        float fres = pow(1.0 - clamp(Nd.z, 0.0, 1.0), 1.6);
        float dSpec = pow(dndh, 6.0) * 0.075 + pow(dndh, 14.0) * 0.15 + pow(dndh, 52.0) * 0.34;

        float offAmt = (0.02 + 0.06 * clamp(ql, 0.0, 1.0)) * 0.34;
        vec2 offDot = vec2(qn.x * offAmt * uLogoSize / uResolution.x,
                           -qn.y * offAmt * uLogoSize / uResolution.y);
        vec3 refrG = texture2D(uScene, clamp(vUv + offDot, 0.001, 0.999)).rgb;
        vec3 green = refrG * vec3(0.58, 0.94, 0.72);
        float qlc = clamp(ql, 0.0, 1.0);
        green += vec3(0.012, 0.06, 0.034) * (0.2 + 0.7 * qlc);
        green += vec3(0.024, 0.096, 0.054) * (0.3 + 0.7 * (1.0 - qlc));
        green += vec3(0.45, 0.85, 0.6) * fres * (0.5 + 0.28 * clamp(dndl, 0.0, 1.0));

        vec2 Lxy = normalize(vec2(-0.42, -0.58));
        float side = max(dot(-qn, Lxy), 0.0);
        float band = exp(-pow((qlc - 0.66) * 2.6, 2.0));
        green += vec3(0.40, 0.80, 0.55) * (side * side) * band * 0.36
          * (0.72 + 0.28 * sin(uTime * 0.8 + qlc * 4.0));
        green += vec3(0.94, 0.98, 0.95) * dSpec;

        col = mix(col, green, bead * 0.81);
        float beadHalo = exp(-max(ql - 1.0, 0.0) * 4.5) * dotM * 0.07 * inBox;
        col += vec3(0.05, 0.22, 0.12) * beadHalo;
      }
    }

    // ---------- Click ripple ----------
    if (uRipple >= 0.0) {
      float rp = clamp(uRipple, 0.0, 1.0);
      float rr = length(p);
      for (int i = 0; i < 3; i++) {
        float fi = float(i);
        float rad = 0.2 + rp * 1.05 + fi * 0.16;
        float ring = smoothstep(0.022, 0.0, abs(rr - rad));
        col += vec3(0.28, 0.48, 0.92) * ring * (1.0 - rp) * 0.24 / (1.0 + fi * 0.7);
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
function mix(a, b, t) {
  return a + (b - a) * t;
}
function hash2(x, y) {
  const v = Math.sin(x * 127.1 + y * 311.7) * 43758.5453123;
  return v - Math.floor(v);
}
function vnoise(x, y) {
  const ix = Math.floor(x);
  const iy = Math.floor(y);
  let fx = x - ix;
  let fy = y - iy;
  fx = fx * fx * (3 - 2 * fx);
  fy = fy * fy * (3 - 2 * fy);
  const a = hash2(ix, iy);
  const b = hash2(ix + 1, iy);
  const c = hash2(ix, iy + 1);
  const d = hash2(ix + 1, iy + 1);
  return (a * (1 - fx) + b * fx) * (1 - fy) + (c * (1 - fx) + d * fx) * fy;
}
function fbm(x, y) {
  let v = 0;
  let a = 0.5;
  for (let i = 0; i < 3; i += 1) {
    v += a * vnoise(x, y);
    const nx = x * 2.03 + 17.1;
    const ny = y * 2.03 + 9.2;
    x = nx;
    y = ny;
    a *= 0.5;
  }
  return v;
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

function createGlyphSdf() {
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
  return { size, data: smooth, texture: tex };
}

function sampleSdfData(sdf, u, v) {
  const s = sdf.size;
  const x = Math.max(0, Math.min(s - 1.0001, u * s - 0.5));
  const y = Math.max(0, Math.min(s - 1.0001, v * s - 0.5));
  const x0 = Math.floor(x);
  const y0 = Math.floor(y);
  const x1 = Math.min(s - 1, x0 + 1);
  const y1 = Math.min(s - 1, y0 + 1);
  const fx = x - x0;
  const fy = y - y0;
  const d = sdf.data;
  const a = d[y0 * s + x0];
  const b = d[y0 * s + x1];
  const c = d[y1 * s + x0];
  const e = d[y1 * s + x1];
  return (a * (1 - fx) + b * fx) * (1 - fy) + (c * (1 - fx) + e * fx) * fy;
}

function buildArrivalTexture(sdf) {
  const size = ARRIVAL_SIZE;
  const n = size * size;
  const unit = 48 / size;
  const mask = new Uint8Array(n);
  for (let y = 0; y < size; y += 1) {
    for (let x = 0; x < size; x += 1) {
      if (sampleSdfData(sdf, (x + 0.5) / size, (y + 0.5) / size) > 0.02) {
        mask[y * size + x] = 1;
      }
    }
  }

  // Connected stroke components (8-neighbour).
  const comp = new Int16Array(n).fill(-1);
  const comps = [];
  for (let i = 0; i < n; i += 1) {
    if (!mask[i] || comp[i] >= 0) continue;
    const id = comps.length;
    const pixels = [];
    const stack = [i];
    comp[i] = id;
    while (stack.length) {
      const q = stack.pop();
      pixels.push(q);
      const qx = q % size;
      const qy = (q - qx) / size;
      for (let dy = -1; dy <= 1; dy += 1) {
        for (let dx = -1; dx <= 1; dx += 1) {
          if (!dx && !dy) continue;
          const nx = qx + dx;
          const ny = qy + dy;
          if (nx < 0 || ny < 0 || nx >= size || ny >= size) continue;
          const j = ny * size + nx;
          if (mask[j] && comp[j] < 0) {
            comp[j] = id;
            stack.push(j);
          }
        }
      }
    }
    comps.push(pixels);
  }

  // Match each stream to its nearest unused stroke component and inlet pixel.
  const used = new Set();
  const inletPx = [];
  for (let s = 0; s < STREAMS.length; s += 1) {
    const ax = STREAMS[s].anchor[0];
    const ay = STREAMS[s].anchor[1];
    let best = null;
    for (let c = 0; c < comps.length; c += 1) {
      if (used.has(c)) continue;
      let bd = 1e18;
      let bp = -1;
      const pixels = comps[c];
      for (let k = 0; k < pixels.length; k += 1) {
        const q = pixels[k];
        const qx = q % size;
        const qy = (q - qx) / size;
        const dx = (qx + 0.5) * unit - ax;
        const dy = (qy + 0.5) * unit - ay;
        const d2 = dx * dx + dy * dy;
        if (d2 < bd) {
          bd = d2;
          bp = q;
        }
      }
      if (!best || bd < best.d) best = { comp: c, px: bp, d: bd };
    }
    if (!best) break;
    used.add(best.comp);
    inletPx.push(best.px);
  }

  const arrival = new Float32Array(n).fill(ARRIVAL_SENTINEL);
  const inlets = [];
  const finishes = [];
  const endpoints = [];

  for (let s = 0; s < inletPx.length; s += 1) {
    const spec = STREAMS[s];
    const start = inletPx[s];
    const compId = comp[start];
    const sx = start % size;
    const sy = (start - sx) / size;
    inlets.push([(sx + 0.5) * unit, (sy + 0.5) * unit]);

    // Dijkstra inside this component only.
    const dist = new Float32Array(n).fill(1e9);
    const heapK = [];
    const heapV = [];
    const push = (k, v) => {
      let i = heapK.length;
      heapK.push(k);
      heapV.push(v);
      while (i > 0) {
        const p = (i - 1) >> 1;
        if (heapK[p] <= heapK[i]) break;
        const tk = heapK[p];
        heapK[p] = heapK[i];
        heapK[i] = tk;
        const tv = heapV[p];
        heapV[p] = heapV[i];
        heapV[i] = tv;
        i = p;
      }
    };
    const pop = () => {
      const k = heapK[0];
      const v = heapV[0];
      const lk = heapK.pop();
      const lv = heapV.pop();
      if (heapK.length) {
        heapK[0] = lk;
        heapV[0] = lv;
        let i = 0;
        for (;;) {
          const l = i * 2 + 1;
          const r = l + 1;
          let m = i;
          if (l < heapK.length && heapK[l] < heapK[m]) m = l;
          if (r < heapK.length && heapK[r] < heapK[m]) m = r;
          if (m === i) break;
          const tk = heapK[m];
          heapK[m] = heapK[i];
          heapK[i] = tk;
          const tv = heapV[m];
          heapV[m] = heapV[i];
          heapV[i] = tv;
          i = m;
        }
      }
      return [k, v];
    };
    dist[start] = 0;
    push(0, start);
    while (heapK.length) {
      const [d, q] = pop();
      if (d > dist[q] + 1e-5) continue;
      const qx = q % size;
      const qy = (q - qx) / size;
      for (let dy = -1; dy <= 1; dy += 1) {
        for (let dx = -1; dx <= 1; dx += 1) {
          if (!dx && !dy) continue;
          const nx = qx + dx;
          const ny = qy + dy;
          if (nx < 0 || ny < 0 || nx >= size || ny >= size) continue;
          const j = ny * size + nx;
          if (comp[j] !== compId) continue;
          const nd = d + (dx && dy ? 1.41421356 : 1);
          if (nd < dist[j]) {
            dist[j] = nd;
            push(nd, j);
          }
        }
      }
    }

    let maxD = 1e-6;
    let farPx = start;
    const pixels = comps[compId];
    for (let k = 0; k < pixels.length; k += 1) {
      if (dist[pixels[k]] > maxD) {
        maxD = dist[pixels[k]];
        farPx = pixels[k];
      }
    }
    endpoints.push([((farPx % size) + 0.5) * unit, (Math.floor(farPx / size) + 0.5) * unit]);
    const fillDur = Math.max(0.5, spec.finish - spec.arrive);
    let maxArr = spec.arrive;
    for (let k = 0; k < pixels.length; k += 1) {
      const q = pixels[k];
      const gn = dist[q] / maxD;
      const qx = q % size;
      const qy = (q - qx) / size;
      const bx = (qx + 0.5) * unit;
      const by = (qy + 0.5) * unit;
      const rough = (fbm(bx * 0.26 + spec.seed * 5.3, by * 0.26 + spec.seed * 2.1) - 0.5) * 0.36;
      const t = gn * fillDur + rough * Math.min(1, gn * 5);
      const arr = spec.arrive + Math.max(0, Math.min(fillDur + 0.22, t));
      arrival[q] = arr;
      if (arr > maxArr) maxArr = arr;
    }
    finishes.push(maxArr);
  }

  // Extend arrival a few pixels outside the strokes so bilinear taps stay smooth.
  for (let pass = 0; pass < 4; pass += 1) {
    const src = arrival.slice();
    for (let y = 1; y < size - 1; y += 1) {
      for (let x = 1; x < size - 1; x += 1) {
        const i = y * size + x;
        if (src[i] < ARRIVAL_SENTINEL) continue;
        let sum = 0;
        let cnt = 0;
        for (let dy = -1; dy <= 1; dy += 1) {
          for (let dx = -1; dx <= 1; dx += 1) {
            if (!dx && !dy) continue;
            const v = src[i + dy * size + dx];
            if (v < ARRIVAL_SENTINEL) {
              sum += v;
              cnt += 1;
            }
          }
        }
        if (cnt) arrival[i] = sum / cnt;
      }
    }
  }

  const data = new Uint8Array(n * 4);
  for (let i = 0; i < n; i += 1) {
    const enc = Math.round(clamp01(arrival[i] / ARRIVAL_RANGE) * 255);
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
  return { texture: tex, size, inlets, finishes, endpoints };
}

function cubicPoint(seg, t) {
  const mt = 1 - t;
  const a = mt * mt * mt;
  const b = 3 * mt * mt * t;
  const c = 3 * mt * t * t;
  const e = t * t * t;
  return {
    x: a * seg[0] + b * seg[2] + c * seg[4] + e * seg[6],
    y: a * seg[1] + b * seg[3] + c * seg[5] + e * seg[7],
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
  const liquidScene = new THREE.Scene();
  const camera = new THREE.OrthographicCamera(0, 1, 1, 0, -10, 10);
  const postScene = new THREE.Scene();
  const postCamera = new THREE.OrthographicCamera(-1, 1, 1, -1, 0, 1);
  const renderTarget = new THREE.WebGLRenderTarget(1, 1, {
    depthBuffer: false,
    stencilBuffer: false,
  });
  renderTarget.texture.minFilter = THREE.LinearFilter;
  renderTarget.texture.magFilter = THREE.LinearFilter;
  const liquidTarget = new THREE.WebGLRenderTarget(1, 1, {
    depthBuffer: false,
    stencilBuffer: false,
  });
  liquidTarget.texture.minFilter = THREE.LinearFilter;
  liquidTarget.texture.magFilter = THREE.LinearFilter;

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
      uTime: { value: 0 },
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
  const sdf = createGlyphSdf();
  const arrival = buildArrivalTexture(sdf);

  /* Water streams feeding each glyph stroke */
  const streams = STREAMS.map((baseSpec, idx) => {
    const inlet = arrival.inlets[idx] || [24, 24];
    const spec = {
      ...baseSpec,
      target: { x: (inlet[0] - 24) / 48, y: (inlet[1] - 24) / 48 },
      finish: arrival.finishes[idx] ?? baseSpec.finish,
    };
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
    liquidScene.add(mesh);
    return { spec, mesh, geo, mat };
  });

  /* Ambient star-dust particles: disorderly drift + pointer magnet */
  const ambientCount = reduced ? 48 : isMobile ? 84 : 200;
  const aPositions = new Float32Array(ambientCount * 3);
  const aSizes = new Float32Array(ambientCount);
  const aAlphas = new Float32Array(ambientCount);
  const aColors = new Float32Array(ambientCount * 3);
  const ambient = [];
  const pickDustColor = () => {
    const roll = Math.random();
    if (roll < 0.74) return [0.58 + Math.random() * 0.12, 0.74 + Math.random() * 0.08, 1.0];
    if (roll < 0.92) return [0.86, 0.92, 1.0];
    return [0.5, 0.84, 0.66];
  };
  for (let i = 0; i < ambientCount; i += 1) {
    const big = Math.random() < 0.22;
    const col = pickDustColor();
    const p = {
      x: Math.random(),
      y: Math.random(),
      vx: (Math.random() - 0.5) * 0.008,
      vy: (Math.random() - 0.5) * 0.006,
      bvx: (Math.random() - 0.5) * 0.008,
      bvy: (Math.random() - 0.5) * 0.006,
      wander: 0.35 + Math.random() * 0.65,
      phase: Math.random() * TAU,
      twSpeed: 0.35 + Math.random() * 0.8,
      size: big ? 4.8 + Math.random() * 2.2 : 1.8 + Math.random() * 2.0,
      alpha: big ? 0.15 + Math.random() * 0.13 : 0.28 + Math.random() * 0.28,
      swirl: Math.random(),
      swirlDir: Math.random() < 0.5 ? 1 : -1,
      fadeIn: 1,
      dead: false,
      respawn: 0,
    };
    ambient.push(p);
    aSizes[i] = p.size;
    aColors[i * 3] = col[0];
    aColors[i * 3 + 1] = col[1];
    aColors[i * 3 + 2] = col[2];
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

  /* Extra trail motes emitted while the pointer sweeps (pulled into the magnet) */
  const trailCount = reduced ? 0 : isMobile ? 36 : 72;
  const tPositions = new Float32Array(Math.max(1, trailCount) * 3);
  const tSizes = new Float32Array(Math.max(1, trailCount));
  const tAlphas = new Float32Array(Math.max(1, trailCount));
  const tColors = new Float32Array(Math.max(1, trailCount) * 3);
  const trailParticles = [];
  for (let i = 0; i < trailCount; i += 1) {
    trailParticles.push({
      active: false,
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      life: 0,
      maxLife: 1,
      age: 0,
      size: 2.4,
      alpha: 0.6,
      green: false,
      swirlDir: 1,
    });
  }
  const trailGeo = new THREE.BufferGeometry();
  trailGeo.setAttribute("position", new THREE.BufferAttribute(tPositions, 3).setUsage(THREE.DynamicDrawUsage));
  trailGeo.setAttribute("aSize", new THREE.BufferAttribute(tSizes, 1).setUsage(THREE.DynamicDrawUsage));
  trailGeo.setAttribute("aAlpha", new THREE.BufferAttribute(tAlphas, 1).setUsage(THREE.DynamicDrawUsage));
  trailGeo.setAttribute("aColor", new THREE.BufferAttribute(tColors, 3).setUsage(THREE.DynamicDrawUsage));
  const trailMat = particleMaterial();
  const trailPoints = new THREE.Points(trailGeo, trailMat);
  trailPoints.frustumCulled = false;
  trailPoints.renderOrder = 3;
  trailPoints.visible = false;
  scene.add(trailPoints);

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
    gSizes[i] = 3.2 + Math.random() * 3.2;
    gColors[i * 3] = 0.28;
    gColors[i * 3 + 1] = 0.80;
    gColors[i * 3 + 2] = 0.5;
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
      size: 3.4,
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
  const endpoints = [];
  const endTimes = [];
  for (let ei = 0; ei < 4; ei += 1) {
    const ep = arrival.endpoints[ei] || [24, 24];
    endpoints.push(new THREE.Vector2((ep[0] - 24) / 48, (ep[1] - 24) / 48));
    endTimes.push(arrival.finishes[ei] ?? 5.4);
  }
  const postMaterial = new THREE.ShaderMaterial({
    uniforms: {
      uScene: { value: renderTarget.texture },
      uSdf: { value: sdf.texture },
      uArrival: { value: arrival.texture },
      uLiquid: { value: liquidTarget.texture },
      uResolution: { value: new THREE.Vector2(1, 1) },
      uCenter: { value: new THREE.Vector2(0, 0) },
      uLogoSize: { value: 240 },
      uSdfTexel: { value: 1 / SDF_SIZE },
      uSdfRange: { value: SDF_RANGE },
      uArrivalTexel: { value: 1 / ARRIVAL_SIZE },
      uArrivalRange: { value: ARRIVAL_RANGE },
      uLiquidTexel: { value: new THREE.Vector2(1, 1) },
      uTime: { value: 0 },
      uGatherTime: { value: 0 },
      uGlyphFade: { value: 1 },
      uDotReveal: { value: 0 },
      uDotScale: { value: 1 },
      uRipple: { value: -1 },
      uEndpoints: { value: endpoints },
      uEndTimes: { value: endTimes },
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
  const magnet = { x: 0, y: 0, strength: 0, init: false };
  let emitInit = false;
  let lastEmitX = 0;
  let lastEmitY = 0;
  let trailCursor = 0;
  const magnetRadius = () => (isMobile ? 120 : 225);
  const absorbRadius = () => (isMobile ? 7 : 11);
  const spawnAmbient = (p, away) => {
    let tries = 0;
    do {
      p.x = 0.03 + Math.random() * 0.94;
      p.y = 0.04 + Math.random() * 0.92;
      tries += 1;
    } while (
      away &&
      magnet.init &&
      tries < 8 &&
      Math.hypot((p.x - magnet.x) * width, (p.y - magnet.y) * height) < magnetRadius() * 1.25
    );
    p.vx = (Math.random() - 0.5) * 0.008;
    p.vy = (Math.random() - 0.5) * 0.006;
    p.bvx = (Math.random() - 0.5) * 0.008;
    p.bvy = (Math.random() - 0.5) * 0.006;
    p.phase = Math.random() * TAU;
    p.fadeIn = 0;
    p.dead = false;
    p.respawn = 0;
  };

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
      const speed = logoSize * (0.36 + Math.random() * 0.84);
      const swirl = (Math.random() - 0.5) * 0.22;
      p.x = x;
      p.y = y;
      p.vx = (dx / len) * speed + (-dy / len) * speed * swirl;
      p.vy = (dy / len) * speed + (dx / len) * speed * swirl;
      p.maxLife = 0.62 + Math.random() * 0.45;
      p.life = p.maxLife;
      p.size = 3.4 + Math.random() * 4.2;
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
    let tailS = 0;
    if (!reduced && phase === "gather") {
      progress = smoothstep(0, 1, clamp01((elapsed - 0.08) / Math.max(0.25, spec.arrive - 0.08)));
      tailS = smoothstep(spec.finish - 1.35, spec.finish, elapsed);
    }
    const visible = !reduced && phase === "gather" && progress > tailS + 0.004;
    stream.mesh.visible = visible;
    stream.mat.uniforms.uAlpha.value = visible ? 1 : 0;
    stream.mat.uniforms.uTime.value = nowTime;
    if (!visible) return;

    const sx = spec.source[0] * width;
    const sy = spec.source[1] * height;
    const tx = stream._tx;
    const ty = stream._ty;
    const wobble = Math.sin(nowTime * 0.35 + spec.seed * 4.0) * 0.022;
    const makeSeg = (ax, ay, bx, by, bend) => {
      const dx = bx - ax;
      const dy = by - ay;
      const len = Math.hypot(dx, dy) || 1;
      const nx = -dy / len;
      const ny = dx / len;
      const bow = (bend + wobble) * len;
      return [
        ax, ay,
        ax + dx * 0.34 + nx * bow, ay + dy * 0.34 + ny * bow,
        ax + dx * 0.68 + nx * bow * 0.6, ay + dy * 0.68 + ny * bow * 0.6,
        bx, by,
      ];
    };

    let segTrunk = null;
    let segBranch;
    if (spec.forkS > 0) {
      const sib = streams.find((other) => other !== stream && other.spec.group === spec.group);
      const otx = sib ? sib._tx : tx;
      const oty = sib ? sib._ty : ty;
      const mx = (tx + otx) * 0.5;
      const my = (ty + oty) * 0.5;
      const fx = sx + (mx - sx) * spec.forkS;
      const fy = sy + (my - sy) * spec.forkS;
      segTrunk = makeSeg(sx, sy, fx, fy, spec.bend * 0.55);
      segBranch = makeSeg(fx, fy, tx, ty, spec.branchBend);
    } else {
      segBranch = makeSeg(sx, sy, tx, ty, spec.bend);
    }
    const pointAt = (sv) => {
      const cs = clamp01(sv);
      if (segTrunk) {
        if (cs <= spec.forkS) return cubicPoint(segTrunk, cs / Math.max(0.001, spec.forkS));
        return cubicPoint(segBranch, (cs - spec.forkS) / Math.max(0.001, 1 - spec.forkS));
      }
      return cubicPoint(segBranch, cs);
    };

    const pos = stream.geo.attributes.position.array;
    const baseHalf = isMobile ? 22 : 34;
    const waveAmp = logoSize * (isMobile ? 0.06 : 0.085);
    const span = progress - tailS;
    for (let i = 0; i <= STREAM_SEGMENTS; i += 1) {
      const sv = tailS + (span * i) / STREAM_SEGMENTS;
      const pt = pointAt(sv);
      const pa = pointAt(Math.max(0, sv - 0.004));
      const pb = pointAt(Math.min(1, sv + 0.004));
      const txD = pb.x - pa.x;
      const tyD = pb.y - pa.y;
      const dLen = Math.hypot(txD, tyD) || 1;
      const perpX = -tyD / dLen;
      const perpY = txD / dLen;
      const wave =
        Math.sin(sv * Math.PI * 2.1 + nowTime * 0.42 + spec.seed * 6.0) *
        Math.sin(sv * Math.PI) *
        waveAmp;
      const x = pt.x + perpX * wave;
      const y = pt.y + perpY * wave;
      const widthMod = 0.76 + 0.24 * Math.sin(sv * 7.5 + nowTime * 0.38 + spec.seed * 5.0);
      const inletTaper = 1.0 - 0.64 * smoothstep(0.68, 1.0, sv);
      const tailFade = Math.sqrt(smoothstep(0.0, 0.03, sv - tailS));
      const headFade = Math.sqrt(smoothstep(0.0, 0.05, progress - sv));
      const hw = baseHalf * spec.width * widthMod * inletTaper * tailFade * headFade;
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
    const rtW = Math.max(1, Math.round(width * dpr));
    const rtH = Math.max(1, Math.round(height * dpr));
    renderTarget.setSize(rtW, rtH);
    liquidTarget.setSize(rtW, rtH);
    postMaterial.uniforms.uLiquidTexel.value.set(1 / rtW, 1 / rtH);
    camera.left = 0;
    camera.right = width;
    camera.top = height;
    camera.bottom = 0;
    camera.updateProjectionMatrix();
    bgMesh.position.set(width / 2, height / 2, -1);
    bgMesh.scale.set(width, height, 1);
    bgMaterial.uniforms.uAspect.value = width / height;
    bgMaterial.uniforms.uTime.value = time;
    ambientMat.uniforms.uPixelRatio.value = dpr;
    trailMat.uniforms.uPixelRatio.value = dpr;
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
    bgMaterial.uniforms.uTime.value = time;

    for (let i = 0; i < streams.length; i += 1) {
      const st = streams[i];
      st._tx = center.x + st.spec.target.x * logoSize;
      st._ty = center.y + st.spec.target.y * logoSize;
    }
    for (let i = 0; i < streams.length; i += 1) {
      updateStream(streams[i], center, time, phaseTime);
    }

    let gatherTime = 99;
    let glyphFade = 1;
    let dotReveal = 1;
    let ripple = -1;
    if (!activeReduced) {
      if (phase === "gather") {
        gatherTime = phaseTime;
        glyphFade = 1;
        dotReveal = smoothstep(5.15, 5.8, phaseTime);
      } else if (phase === "hold") {
        gatherTime = 99;
        glyphFade = 1;
        dotReveal = 1;
      } else if (phase === "burst") {
        gatherTime = 99;
        glyphFade = 1 - smoothstep(0.0, 0.36, phaseTime);
        dotReveal = 1 - smoothstep(0.0, 0.26, phaseTime);
        ripple = clamp01(phaseTime / BURST_SECONDS);
      }
    }
    const dotScale = 1 + (phase === "hold" && !activeReduced ? 0.035 * Math.sin(time * 2.8) : 0);
    postMaterial.uniforms.uCenter.value.set(center.x, center.y);
    postMaterial.uniforms.uTime.value = time;
    postMaterial.uniforms.uGatherTime.value = gatherTime;
    postMaterial.uniforms.uGlyphFade.value = glyphFade;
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
          local = clamp01((phaseTime - 1.8 - p.delay * 0.5) / 3.2);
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
          ga[i] = smoothstep(0, 0.16, local) * (1 - smoothstep(0.82, 1, local)) * 0.8;
        } else {
          ga[i] = (1 - e) * 0.48;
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
      const drag = Math.pow(0.984, dt * 60);
      let anyVisible = false;
      for (let i = 0; i < burstParticles.length; i += 1) {
        const p = burstParticles[i];
        if (p.life > 0) {
          p.life -= dt;
          p.x += p.vx * dt;
          p.y += p.vy * dt;
          p.vx *= drag;
          p.vy *= drag;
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

    // Pointer magnet state
    if (activeReduced) {
      magnet.strength = 0;
    } else {
      if (pointer.inside && !magnet.init) {
        magnet.x = pointer.x / width;
        magnet.y = pointer.y / height;
        magnet.init = true;
      }
      if (pointer.inside) {
        const mEase = 1 - Math.exp(-dt * 16);
        magnet.x += (pointer.x / width - magnet.x) * mEase;
        magnet.y += (pointer.y / height - magnet.y) * mEase;
      }
      const sTarget = pointer.inside ? 1 : 0;
      magnet.strength += (sTarget - magnet.strength) * (1 - Math.exp(-dt * (sTarget > magnet.strength ? 6.5 : 2.8)));
    }
    const mRadius = magnetRadius();
    const absorbR = absorbRadius();

    // Ambient star-dust: disorderly wander + magnet attraction and respawn
    const ap = ambientGeo.attributes.position.array;
    const aa = ambientGeo.attributes.aAlpha.array;
    for (let i = 0; i < ambient.length; i += 1) {
      const p = ambient[i];
      if (!activeReduced) {
        if (p.dead) {
          p.respawn -= dt;
          if (p.respawn <= 0) spawnAmbient(p, true);
        } else {
          const wx =
            p.bvx +
            Math.sin(p.y * 10.5 + time * 0.7 * p.wander + p.phase) * 0.005 +
            Math.cos(p.x * 7.5 - time * 0.55 * p.wander + p.phase * 1.6) * 0.0026;
          const wy =
            p.bvy +
            Math.cos(p.x * 9.5 + time * 0.62 * p.wander + p.phase * 1.4) * 0.005 +
            Math.sin(p.y * 7.0 - time * 0.48 * p.wander + p.phase * 0.7) * 0.0026;
          const steer = Math.min(1, dt * 1.15);
          p.vx += (wx - p.vx) * steer;
          p.vy += (wy - p.vy) * steer;
          if (magnet.strength > 0.004 && magnet.init) {
            const ppx = p.x * width;
            const ppy = p.y * height;
            const dxm = ppx - magnet.x * width;
            const dym = ppy - magnet.y * height;
            const dist = Math.hypot(dxm, dym) || 1;
            if (dist < mRadius) {
              const f = 1 - dist / mRadius;
              const ux = dxm / dist;
              const uy = dym / dist;
              const pull = f * f * 1750 * magnet.strength;
              const swirl = f * (520 + 300 * p.swirl) * magnet.strength;
              const ax = -ux * pull - uy * swirl * p.swirlDir;
              const ay = -uy * pull + ux * swirl * p.swirlDir;
              p.vx += (ax / width) * dt;
              p.vy += (ay / height) * dt;
              const damp = Math.max(0, 1 - f * magnet.strength * dt * 2.0);
              p.vx *= damp;
              p.vy *= damp;
              if (dist < absorbR) {
                p.dead = true;
                p.respawn = 0.35 + Math.random() * 0.55;
              }
            }
          }
          if (!p.dead) {
            p.x += p.vx * dt;
            p.y += p.vy * dt;
            const margin = 0.03;
            if (p.x < -margin) p.x = 1 + margin;
            else if (p.x > 1 + margin) p.x = -margin;
            if (p.y < -margin) p.y = 1 + margin;
            else if (p.y > 1 + margin) p.y = -margin;
            p.fadeIn = Math.min(1, p.fadeIn + dt * 1.7);
          }
        }
      }
      ap[i * 3] = p.x * width;
      ap[i * 3 + 1] = (1 - p.y) * height;
      ap[i * 3 + 2] = 0.04;
      const tw = activeReduced ? 0.7 : 0.62 + 0.38 * Math.sin(time * p.twSpeed + p.phase);
      aa[i] = p.dead ? 0 : p.alpha * tw * (activeReduced ? 0.62 : p.fadeIn);
    }
    ambientGeo.attributes.position.needsUpdate = true;
    ambientGeo.attributes.aAlpha.needsUpdate = true;

    // Trail motes: emitted around a moving pointer, then sucked into the magnet
    if (trailCount) {
      if (!activeReduced && pointer.inside && magnet.strength > 0.25) {
        if (!emitInit) {
          emitInit = true;
          lastEmitX = pointer.x;
          lastEmitY = pointer.y;
        }
        const mdx = pointer.x - lastEmitX;
        const mdy = pointer.y - lastEmitY;
        const md = Math.hypot(mdx, mdy);
        const stepLen = isMobile ? 10 : 13;
        if (md > stepLen) {
          const moveAng = Math.atan2(mdy, mdx);
          const nEmit = Math.min(4, 1 + Math.floor(md / (stepLen * 1.6)));
          for (let k = 0; k < nEmit; k += 1) {
            const tr = trailParticles[trailCursor];
            trailCursor = (trailCursor + 1) % trailCount;
            const ang = moveAng + Math.PI + (Math.random() - 0.5) * 2.6;
            const rad = (isMobile ? 22 : 30) + Math.random() * mRadius * 0.55;
            tr.active = true;
            tr.x = Math.min(0.98, Math.max(0.02, (pointer.x + Math.cos(ang) * rad) / width));
            tr.y = Math.min(0.98, Math.max(0.02, (pointer.y + Math.sin(ang) * rad) / height));
            const tang = 0.4 + Math.random() * 0.8;
            tr.vx = (Math.cos(ang) * 40 - Math.sin(ang) * tang * 60) / width;
            tr.vy = (Math.sin(ang) * 40 + Math.cos(ang) * tang * 60) / height;
            tr.maxLife = 1.1 + Math.random() * 0.9;
            tr.life = tr.maxLife;
            tr.age = 0;
            tr.size = isMobile ? 2.4 + Math.random() * 2.6 : 2.6 + Math.random() * 3.0;
            tr.alpha = 0.62 + Math.random() * 0.3;
            tr.green = Math.random() < 0.08;
            tr.swirlDir = Math.random() < 0.5 ? 1 : -1;
          }
          lastEmitX = pointer.x;
          lastEmitY = pointer.y;
        }
      } else if (!pointer.inside) {
        emitInit = false;
      }

      const tp = trailGeo.attributes.position.array;
      const ts = trailGeo.attributes.aSize.array;
      const ta = trailGeo.attributes.aAlpha.array;
      const tc = trailGeo.attributes.aColor.array;
      let anyTrail = false;
      for (let i = 0; i < trailCount; i += 1) {
        const tr = trailParticles[i];
        if (!tr.active) {
          ta[i] = 0;
          continue;
        }
        if (!activeReduced) {
          tr.age += dt;
          tr.life -= dt;
          const tpx = tr.x * width;
          const tpy = tr.y * height;
          const dxm = tpx - magnet.x * width;
          const dym = tpy - magnet.y * height;
          const dist = Math.hypot(dxm, dym) || 1;
          const mstr = Math.max(magnet.strength, 0.25);
          if (dist < mRadius * 1.45 && magnet.init) {
            const f = Math.max(0, 1 - dist / (mRadius * 1.45));
            const ux = dxm / dist;
            const uy = dym / dist;
            const pull = (800 + f * f * 2400) * mstr;
            const swirl = (380 + f * 850) * mstr;
            const ax = -ux * pull - uy * swirl * tr.swirlDir;
            const ay = -uy * pull + ux * swirl * tr.swirlDir;
            tr.vx += (ax / width) * dt;
            tr.vy += (ay / height) * dt;
            const damp = Math.max(0, 1 - dt * 1.1);
            tr.vx *= damp;
            tr.vy *= damp;
          }
          tr.x += tr.vx * dt;
          tr.y += tr.vy * dt;
          if (tr.life <= 0 || dist < absorbR + 2) {
            tr.active = false;
            ta[i] = 0;
            continue;
          }
        }
        const ageFade = smoothstep(0, 0.12, tr.age);
        const lifeFade = Math.pow(Math.max(0, tr.life / tr.maxLife), 0.7);
        tp[i * 3] = tr.x * width;
        tp[i * 3 + 1] = (1 - tr.y) * height;
        tp[i * 3 + 2] = 0.3;
        ts[i] = tr.size * (0.7 + 0.3 * lifeFade);
        ta[i] = tr.alpha * ageFade * lifeFade * (0.7 + 0.3 * magnet.strength);
        if (tr.green) {
          tc[i * 3] = 0.5;
          tc[i * 3 + 1] = 0.86;
          tc[i * 3 + 2] = 0.64;
        } else {
          tc[i * 3] = 0.76;
          tc[i * 3 + 1] = 0.88;
          tc[i * 3 + 2] = 1.0;
        }
        if (ta[i] > 0.008) anyTrail = true;
      }
      trailGeo.attributes.position.needsUpdate = true;
      trailGeo.attributes.aSize.needsUpdate = true;
      trailGeo.attributes.aAlpha.needsUpdate = true;
      trailGeo.attributes.aColor.needsUpdate = true;
      trailPoints.visible = anyTrail;
    }
  };

  const renderFrame = () => {
    renderer.setRenderTarget(renderTarget);
    renderer.render(scene, camera);
    renderer.setRenderTarget(liquidTarget);
    renderer.render(liquidScene, camera);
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
