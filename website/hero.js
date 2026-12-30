/* Snet hero — dependency-free Canvas2D implementation.
   Soft liquid currents flow in from the Hero edges while a noise field
   gradually fills the exact Snet glyph SDF; the finished logo is shaded
   as a transparent water bead with refracted highlights. Green particles
   gather into a green droplet. Pointer movement drags the center with a
   little inertia; clicking sends out a ripple and restarts the gather. */
(function () {
  "use strict";
  var canvas = document.getElementById("hero-canvas");
  if (!canvas) return;
  var ctx = canvas.getContext("2d");
  if (!ctx) return;

  var LOGO_PATHS = [
    "M0.25342178 143.31741C-2.5780296 142.68448 -5.1462059 140.91458 -6.709774 138.20639C-9.6741104 133.07202 -7.9123192 126.49692 -2.7779446 123.53259C-2.7590294 123.52167 -2.7400856 123.5108 -2.7211285 123.5L-1.4439793 125.7121C-5.3260651 127.9534 -6.6581573 132.92484 -4.4168396 136.80692C-3.2168312 138.88538 -1.2342319 140.23288 0.94477272 140.69235C0.89010429 141.14902 0.80089569 141.60361 0.6795578 142.05637C0.56341362 142.48984 0.42096901 142.91 0.25221443 143.31693L0.25342178 143.31741Z",
    "M-18.211201 135.67996C-15.375092 136.31061 -12.80196 138.08167 -11.23621 140.79361C-8.2718697 145.92801 -10.03368 152.50308 -15.168037 155.46744C-15.186958 155.47836 -15.205906 155.48923 -15.224857 155.5L-16.50201 153.28793C-12.61993 151.0466 -11.287838 146.07516 -13.52916 142.19308C-14.726967 140.11844 -16.704521 138.77203 -18.878838 138.31018C-18.823986 137.82266 -18.731064 137.33737 -18.601582 136.85416C-18.49369 136.45151 -18.363094 136.06027 -18.209797 135.68054L-18.211201 135.67996Z",
    "M2.6285439 132.70486C6.3339405 139.1228 4.1317101 147.34171 -2.2862396 151.04712C-5.0948792 152.66867 -8.2484283 153.15884 -11.217655 152.65945C-10.647442 151.84338 -10.193951 150.96848 -9.8565674 150.03516C-7.7610245 150.21561 -5.5914574 149.77881 -3.6333828 148.64832C1.4540215 145.71109 3.1996937 139.19611 0.2624855 134.1087C-0.83717155 132.20404 -2.4383278 130.76776 -4.2782936 129.87027C-4.0366497 129.27515 -3.7192822 128.71817 -3.3271942 128.19894C-3.1492271 127.96329 -2.9595051 127.74039 -2.7580166 127.53024C-0.57996368 128.67117 1.3100395 130.42111 2.6285439 132.70486ZM-15.153206 151.35251C-17.367996 150.21393 -19.291885 148.44739 -20.628494 146.13232C-24.3339 139.71436 -22.131668 131.49545 -15.713707 127.79007C-12.875294 126.15134 -9.6846352 125.66806 -6.6879349 126.19397C-7.2689533 127.01135 -7.732132 127.88812 -8.0777779 128.82401C-10.165981 128.6489 -12.326481 129.08664 -14.277115 130.21286C-19.364513 133.15005 -21.110195 139.66501 -18.17297 144.75241C-17.076893 146.65091 -15.482613 148.08401 -13.650188 148.98209C-13.896187 149.60764 -14.224415 150.19171 -14.634315 150.73453C-14.797737 150.95093 -14.971085 151.15656 -15.154327 151.35144L-15.153206 151.35251Z",
  ];
  var LOGO_TX = 33;
  var LOGO_TY = -115.5;
  var LOGO_DOT = { x: 24.008, y: 23.926, r: 1.9286 };
  var TAU = Math.PI * 2;
  var SDF_RANGE = 10;

  var GATHER_SECONDS = 3.4;
  var BURST_SECONDS = 0.95;
  var STREAM_SEGMENTS = 34;

  var STREAMS = [
    { source: [0.4, -0.06], target: { x: -0.12, y: -0.18 }, bend: 0.12, seed: 0.2, width: 1.25 },
    { source: [1.03, 0.22], target: { x: 0.16, y: -0.04 }, bend: 0.1, seed: 0.55, width: 1.0 },
    { source: [0.78, 1.08], target: { x: 0.02, y: 0.22 }, bend: 0.13, seed: 0.86, width: 1.15 },
  ];

  var reduce = false;
  try {
    reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  } catch (e) {}

  var dpr = 1;
  var W = 1;
  var H = 1;
  var logoSize = 240;
  var isMobile = window.innerWidth < 768;
  var time = 0;
  var phase = "gather";
  var phaseTime = 0;
  var running = false;
  var raf = 0;
  var last = 0;
  var inView = true;
  var staticDirty = true;

  var pointer = { x: 0, y: 0, active: false, inside: false, touchDown: false };
  var focus = { x: 0, y: 0, tx: 0, ty: 0 };
  var focusInit = false;

  function clamp01(v) {
    return Math.max(0, Math.min(1, v));
  }
  function smoothstep(a, b, x) {
    var t = clamp01((x - a) / Math.max(0.0001, b - a));
    return t * t * (3 - 2 * t);
  }
  function mix(a, b, t) {
    return a + (b - a) * t;
  }
  function norm3(x, y, z) {
    var l = Math.hypot(x, y, z) || 1;
    return [x / l, y / l, z / l];
  }

  /* ---------- deterministic noise ---------- */
  function hash2(x, y) {
    var v = Math.sin(x * 127.1 + y * 311.7) * 43758.5453123;
    return v - Math.floor(v);
  }
  function vnoise(x, y) {
    var ix = Math.floor(x);
    var iy = Math.floor(y);
    var fx = x - ix;
    var fy = y - iy;
    fx = fx * fx * (3 - 2 * fx);
    fy = fy * fy * (3 - 2 * fy);
    var a = hash2(ix, iy);
    var b = hash2(ix + 1, iy);
    var c = hash2(ix, iy + 1);
    var d = hash2(ix + 1, iy + 1);
    return (a * (1 - fx) + b * fx) * (1 - fy) + (c * (1 - fx) + d * fx) * fy;
  }
  function fbm(x, y) {
    var v = 0;
    var a = 0.5;
    for (var i = 0; i < 3; i += 1) {
      v += a * vnoise(x, y);
      var nx = x * 2.03 + 17.1;
      var ny = y * 2.03 + 9.2;
      x = nx;
      y = ny;
      a *= 0.5;
    }
    return v;
  }

  /* ---------- SDF of the exact SVG glyph ---------- */
  function blurSdf(input, size) {
    var n = size * size;
    var tmp = new Float32Array(n);
    var out = new Float32Array(n);
    for (var y = 0; y < size; y += 1) {
      var row = y * size;
      for (var x = 0; x < size; x += 1) {
        var l = input[row + (x > 0 ? x - 1 : 0)];
        var r = input[row + (x < size - 1 ? x + 1 : size - 1)];
        tmp[row + x] = (l + 2 * input[row + x] + r) * 0.25;
      }
    }
    for (var y2 = 0; y2 < size; y2 += 1) {
      var up = (y2 > 0 ? y2 - 1 : 0) * size;
      var dn = (y2 < size - 1 ? y2 + 1 : size - 1) * size;
      var mid = y2 * size;
      for (var x2 = 0; x2 < size; x2 += 1) {
        out[mid + x2] = (tmp[up + x2] + 2 * tmp[mid + x2] + tmp[dn + x2]) * 0.25;
      }
    }
    return out;
  }

  function createSdf(size) {
    var c = document.createElement("canvas");
    c.width = c.height = size;
    var g = c.getContext("2d", { willReadFrequently: true });
    var s = size / 48;
    g.fillStyle = "#ffffff";
    try {
      var mx = new DOMMatrix([s, 0, 0, s, LOGO_TX * s, LOGO_TY * s]);
      for (var i = 0; i < LOGO_PATHS.length; i += 1) {
        var p = new Path2D();
        p.addPath(new Path2D(LOGO_PATHS[i]), mx);
        g.fill(p);
      }
    } catch (e) {
      g.setTransform(s, 0, 0, s, LOGO_TX * s, LOGO_TY * s);
      for (var j = 0; j < LOGO_PATHS.length; j += 1) g.fill(new Path2D(LOGO_PATHS[j]));
    }
    var img = g.getImageData(0, 0, size, size).data;
    var n = size * size;
    var mask = new Uint8Array(n);
    for (var k = 0; k < n; k += 1) mask[k] = img[k * 4 + 3] > 127 ? 1 : 0;

    function chamfer(zeroInside) {
      var d = new Float32Array(n);
      var INF = 1e6;
      for (var idx = 0; idx < n; idx += 1) {
        d[idx] = (mask[idx] === 1) === zeroInside ? 0 : INF;
      }
      for (var y = 0; y < size; y += 1) {
        for (var x = 0; x < size; x += 1) {
          var q = y * size + x;
          var v = d[q];
          if (v === 0) continue;
          if (x > 0) v = Math.min(v, d[q - 1] + 1);
          if (y > 0) {
            v = Math.min(v, d[q - size] + 1);
            if (x > 0) v = Math.min(v, d[q - size - 1] + 1.41421356);
            if (x < size - 1) v = Math.min(v, d[q - size + 1] + 1.41421356);
          }
          d[q] = v;
        }
      }
      for (var y2 = size - 1; y2 >= 0; y2 -= 1) {
        for (var x2 = size - 1; x2 >= 0; x2 -= 1) {
          var q2 = y2 * size + x2;
          var v2 = d[q2];
          if (v2 === 0) continue;
          if (x2 < size - 1) v2 = Math.min(v2, d[q2 + 1] + 1);
          if (y2 < size - 1) {
            v2 = Math.min(v2, d[q2 + size] + 1);
            if (x2 < size - 1) v2 = Math.min(v2, d[q2 + size + 1] + 1.41421356);
            if (x2 > 0) v2 = Math.min(v2, d[q2 + size - 1] + 1.41421356);
          }
          d[q2] = v2;
        }
      }
      return d;
    }
    var dInside = chamfer(false);
    var dOut = chamfer(true);
    var unit = 48 / size;
    var dist = new Float32Array(n);
    for (var t = 0; t < n; t += 1) {
      dist[t] = (mask[t] ? dInside[t] : -dOut[t]) * unit;
    }
    for (var pass = 0; pass < 3; pass += 1) dist = blurSdf(dist, size);
    return { size: size, data: dist };
  }

  function sdfSample(sdf, u, v) {
    var s = sdf.size;
    var x = Math.max(0, Math.min(s - 1.0001, u * s - 0.5));
    var y = Math.max(0, Math.min(s - 1.0001, v * s - 0.5));
    var x0 = Math.floor(x);
    var y0 = Math.floor(y);
    var x1 = Math.min(s - 1, x0 + 1);
    var y1 = Math.min(s - 1, y0 + 1);
    var fx = x - x0;
    var fy = y - y0;
    var d = sdf.data;
    var a = d[y0 * s + x0];
    var b = d[y0 * s + x1];
    var c = d[y1 * s + x0];
    var e = d[y1 * s + x1];
    return (a * (1 - fx) + b * fx) * (1 - fy) + (c * (1 - fx) + e * fx) * fy;
  }

  /* ---------- logo sprite + reveal masks ---------- */
  var sdf = createSdf(isMobile ? 192 : 256);

  function buildRevealMasks() {
    var size = isMobile ? 160 : 192;
    var frames = isMobile ? 28 : 36;
    var n = size * size;
    var distArr = new Float32Array(n);
    var noiseArr = new Float32Array(n);
    for (var y = 0; y < size; y += 1) {
      for (var x = 0; x < size; x += 1) {
        var u = (x + 0.5) / size;
        var v = (y + 0.5) / size;
        var i = y * size + x;
        distArr[i] = sdfSample(sdf, u, v);
        var px = u - 0.5;
        var py = v - 0.5;
        var n1 = fbm(px * 5.2 + 0.08, py * 5.2 - 0.06);
        var n2 = fbm(px * 10.5 - 0.05 + 7.3, py * 10.5 + 0.07 + 7.3);
        noiseArr[i] = n1 * 0.64 + n2 * 0.36;
      }
    }
    var masks = [];
    for (var k = 0; k < frames; k += 1) {
      var e = frames === 1 ? 1 : k / (frames - 1);
      var threshold = mix(4.5, -0.25, e);
      var softness = mix(1.4, 0.7, e);
      var noiseAmp = mix(6.0, 0.0, e * e);
      var c = document.createElement("canvas");
      c.width = c.height = size;
      var g = c.getContext("2d");
      var data = g.createImageData(size, size);
      var d = data.data;
      for (var j = 0; j < n; j += 1) {
        var field = distArr[j] + (noiseArr[j] - 0.5) * noiseAmp;
        var a = smoothstep(threshold, threshold + softness, field);
        d[j * 4] = 255;
        d[j * 4 + 1] = 255;
        d[j * 4 + 2] = 255;
        d[j * 4 + 3] = a * 255;
      }
      g.putImageData(data, 0, 0);
      masks.push(c);
    }
    return { masks: masks, frames: frames, size: size };
  }

  function buildLogoSprite() {
    var S = isMobile ? 384 : 512;
    var shade = document.createElement("canvas");
    shade.width = shade.height = S;
    var hold = document.createElement("canvas");
    hold.width = hold.height = S;
    var sctx = shade.getContext("2d");
    var hctx = hold.getContext("2d");
    var sImg = sctx.createImageData(S, S);
    var hImg = hctx.createImageData(S, S);
    var L = norm3(-0.4, -0.6, 0.7);
    var Hv = norm3(L[0], L[1], L[2] + 1);
    var B = norm3(0.45, 0.72, 0.45);
    var st = 2.2 / sdf.size;
    var sd = sImg.data;
    var hd = hImg.data;
    var refr = [0.028, 0.036, 0.06];
    for (var y = 0; y < S; y += 1) {
      for (var x = 0; x < S; x += 1) {
        var u = (x + 0.5) / S;
        var v = (y + 0.5) / S;
        var dist = sdfSample(sdf, u, v);
        var gx = sdfSample(sdf, u + st, v) - sdfSample(sdf, u - st, v);
        var gy = sdfSample(sdf, u, v + st) - sdfSample(sdf, u, v - st);
        var gl = Math.hypot(gx, gy);
        if (gl > 1e-5) {
          gx /= gl;
          gy /= gl;
        } else {
          gx = 0;
          gy = 0;
        }
        var depth = Math.max(0, Math.min(1.55, dist)) / 1.55;
        var nz = Math.sqrt(Math.max(0, 1 - (1 - depth) * (1 - depth)));
        var nx = -gx * (1 - depth);
        var ny = -gy * (1 - depth);
        var nz2 = nz + 0.06;
        var nl = Math.hypot(nx, ny, nz2) || 1;
        nx /= nl;
        ny /= nl;
        nz2 /= nl;
        var ndl = Math.max(0, nx * L[0] + ny * L[1] + nz2 * L[2]);
        var ndh = Math.max(0, nx * Hv[0] + ny * Hv[1] + nz2 * Hv[2]);
        var spec = Math.pow(ndh, 30) * 0.85 + Math.pow(ndh, 7) * 0.12;
        var rim = Math.pow(1 - Math.max(0, Math.min(1, nz2)), 1.6);
        var facing = 0.5 + 0.5 * ndl;
        var bd = Math.max(0, nx * B[0] + ny * B[1] + nz2 * B[2]);
        var bounce = (Math.pow(bd, 18) * 0.22 + Math.pow(bd, 4) * 0.05) * (1 - ndl);
        var thick = 0.32 + 0.68 * depth;
        var body = (0.18 + 0.24 * facing) * thick;
        var rimF = rim * (0.36 + 0.4 * facing) * 0.95;
        var r =
          refr[0] * 0.86 * (0.72 + 0.28 * facing) +
          0.16 * body +
          0.66 * rimF +
          0.35 * bounce +
          0.94 * spec;
        var g =
          refr[1] * 0.95 * (0.72 + 0.28 * facing) +
          0.27 * body +
          0.82 * rimF +
          0.55 * bounce +
          0.98 * spec;
        var b =
          refr[2] * 1.1 * (0.72 + 0.28 * facing) +
          0.5 * body +
          1.0 * rimF +
          0.95 * bounce +
          1.0 * spec;
        r = Math.max(0, Math.min(1, r));
        g = Math.max(0, Math.min(1, g));
        b = Math.max(0, Math.min(1, b));
        var idx = (y * S + x) * 4;
        sd[idx] = r * 255;
        sd[idx + 1] = g * 255;
        sd[idx + 2] = b * 255;
        sd[idx + 3] = 255;
        hd[idx] = r * 255;
        hd[idx + 1] = g * 255;
        hd[idx + 2] = b * 255;
        hd[idx + 3] = smoothstep(-0.25, 0.45, dist) * 255;
      }
    }
    sctx.putImageData(sImg, 0, 0);
    hctx.putImageData(hImg, 0, 0);
    var tempA = document.createElement("canvas");
    tempA.width = tempA.height = S;
    var tempB = document.createElement("canvas");
    tempB.width = tempB.height = S;
    var glint = document.createElement("canvas");
    glint.width = glint.height = S;
    return {
      shade: shade,
      hold: hold,
      tempA: tempA,
      tempB: tempB,
      glint: glint,
      glintCtx: glint.getContext("2d"),
      tempActx: tempA.getContext("2d"),
      tempBctx: tempB.getContext("2d"),
      size: S,
    };
  }

  function buildGreenBead() {
    var S = 96;
    var c = document.createElement("canvas");
    c.width = c.height = S;
    var g = c.getContext("2d");
    var img = g.createImageData(S, S);
    var d = img.data;
    var L = norm3(-0.4, -0.6, 0.7);
    var Hv = norm3(L[0], L[1], L[2] + 1);
    for (var y = 0; y < S; y += 1) {
      for (var x = 0; x < S; x += 1) {
        var qx = ((x + 0.5) / S - 0.5) * 2;
        var qy = ((y + 0.5) / S - 0.5) * 2;
        var ql = Math.hypot(qx, qy);
        var a = 1 - smoothstep(0.96, 1.02, ql);
        var clampQ = Math.min(1, ql);
        var nx = qx;
        var ny = qy;
        var nz = Math.sqrt(Math.max(0, 1 - clampQ * clampQ)) + 0.08;
        var nl = Math.hypot(nx, ny, nz) || 1;
        nx /= nl;
        ny /= nl;
        nz /= nl;
        var ndl = Math.max(0, nx * L[0] + ny * L[1] + nz * L[2]);
        var ndh = Math.max(0, nx * Hv[0] + ny * Hv[1] + nz * Hv[2]);
        var spec = Math.pow(ndh, 38) * 0.95 + Math.pow(ndh, 8) * 0.12;
        var rim = Math.pow(1 - Math.max(0, Math.min(1, nz)), 1.9);
        var r = 0.028 * 0.62 * (0.55 + 0.28 * ndl) + 0.05 * (0.55 + 0.45 * (1 - clampQ)) + 0.42 * rim * 0.5 + 0.96 * spec;
        var g2 = 0.036 * 1.0 * (0.55 + 0.28 * ndl) + 0.26 * (0.55 + 0.45 * (1 - clampQ)) + 1.0 * rim * 0.5 + 1.0 * spec;
        var b = 0.06 * 0.76 * (0.55 + 0.28 * ndl) + 0.13 * (0.55 + 0.45 * (1 - clampQ)) + 0.66 * rim * 0.5 + 0.97 * spec;
        var idx = (y * S + x) * 4;
        d[idx] = Math.max(0, Math.min(1, r)) * 255;
        d[idx + 1] = Math.max(0, Math.min(1, g2)) * 255;
        d[idx + 2] = Math.max(0, Math.min(1, b)) * 255;
        d[idx + 3] = a * 255;
      }
    }
    g.putImageData(img, 0, 0);
    return c;
  }

  var sdfReady = !!sdf;
  var revealMasks = sdfReady ? buildRevealMasks() : null;
  var sprite = sdfReady ? buildLogoSprite() : null;
  var greenBead = buildGreenBead();

  function buildParticleSprite(r, g, b, size) {
    var s = size || 48;
    var c = document.createElement("canvas");
    c.width = c.height = s;
    var gc = c.getContext("2d");
    var grd = gc.createRadialGradient(s / 2, s / 2, 0, s / 2, s / 2, s / 2);
    grd.addColorStop(0, "rgba(" + r + "," + g + "," + b + ",1)");
    grd.addColorStop(0.26, "rgba(" + r + "," + g + "," + b + ",0.72)");
    grd.addColorStop(0.6, "rgba(" + r + "," + g + "," + b + ",0.16)");
    grd.addColorStop(1, "rgba(" + r + "," + g + "," + b + ",0)");
    gc.fillStyle = grd;
    gc.fillRect(0, 0, s, s);
    return c;
  }
  var blueSprite = buildParticleSprite(120, 170, 255, 48);
  var greenSprite = buildParticleSprite(120, 240, 165, 48);

  function sampleLogoPaths() {
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("aria-hidden", "true");
    svg.style.cssText =
      "position:absolute;left:-9999px;top:-9999px;width:0;height:0;overflow:hidden;pointer-events:none";
    document.body.appendChild(svg);
    var result = LOGO_PATHS.map(function (d) {
      var el = document.createElementNS(ns, "path");
      el.setAttribute("d", d);
      svg.appendChild(el);
      var pts = [];
      var len = 0;
      try {
        len = el.getTotalLength();
      } catch (e) {
        len = 0;
      }
      if (len > 0) {
        for (var i = 0; i <= 40; i += 1) {
          var p = el.getPointAtLength((len * i) / 40);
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
  var sample = sampleLogoPaths();

  /* ---------- ambient / green / burst particles ---------- */
  var ambient = [];
  function seedAmbient() {
    var target = reduce ? 40 : isMobile ? 56 : 130;
    ambient.length = 0;
    for (var i = 0; i < target; i += 1) {
      ambient.push({
        x: Math.random(),
        y: Math.random(),
        vx: (Math.random() - 0.5) * 0.012,
        vy: (Math.random() - 0.5) * 0.008,
        size: 2.4 + Math.random() * 3.8,
        alpha: 0.14 + Math.random() * 0.28,
        phase: Math.random() * TAU,
        speed: 0.4 + Math.random() * 1.0,
      });
    }
  }
  seedAmbient();

  var greenParticles = [];
  for (var gi = 0; gi < (isMobile ? 36 : 56); gi += 1) {
    greenParticles.push({
      angle: Math.random() * TAU,
      radius: 0.32 + Math.random() * 0.36,
      delay: Math.random() * 0.65,
      turns: 0.55 + Math.random() * 0.9,
      size: 4.5 + Math.random() * 4.2,
    });
  }
  var burstParticles = [];
  for (var bi = 0; bi < (isMobile ? 90 : 170); bi += 1) {
    burstParticles.push({
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      life: 0,
      maxLife: 1,
      size: 4,
      green: false,
    });
  }

  /* ---------- focus / interaction ---------- */
  function getAnchor() {
    return {
      x: W * (isMobile ? 0.5 : 0.565),
      y: H * (isMobile ? 0.46 : 0.45),
    };
  }
  function clampFocus(x, y) {
    var mx = logoSize * 0.34;
    var my = logoSize * 0.37;
    return {
      x: Math.max(mx, Math.min(W - mx, x)),
      y: Math.max(my, Math.min(H - my, y)),
    };
  }
  function setFocusTarget(x, y) {
    var c = clampFocus(x, y);
    focus.tx = c.x;
    focus.ty = c.y;
  }
  function resetFocusTarget() {
    var a = getAnchor();
    setFocusTarget(a.x, a.y);
  }
  function startGather() {
    phase = "gather";
    phaseTime = 0;
    for (var i = 0; i < burstParticles.length; i += 1) burstParticles[i].life = 0;
  }
  function spawnBurst(center) {
    if (reduce) return;
    for (var i = 0; i < burstParticles.length; i += 1) {
      var p = burstParticles[i];
      var isGreen = i % 6 === 0;
      var x;
      var y;
      if (isGreen) {
        var ang = Math.random() * TAU;
        var r = logoSize * 0.025 + Math.random() * logoSize * 0.03;
        x = center.x + Math.cos(ang) * r;
        y = center.y + Math.sin(ang) * r;
      } else {
        var path = sample[i % sample.length];
        var pt = path[Math.floor(Math.random() * path.length)];
        x = center.x + pt.x * logoSize;
        y = center.y + pt.y * logoSize;
      }
      var dx = x - center.x;
      var dy = y - center.y;
      var len = Math.hypot(dx, dy) || 1;
      var speed = logoSize * (0.36 + Math.random() * 0.82);
      var swirl = (Math.random() - 0.5) * 0.2;
      p.x = x;
      p.y = y;
      p.vx = (dx / len) * speed + (-dy / len) * speed * swirl;
      p.vy = (dy / len) * speed + (dx / len) * speed * swirl;
      p.maxLife = 0.62 + Math.random() * 0.45;
      p.life = p.maxLife;
      p.size = 4 + Math.random() * 4.4;
      p.green = isGreen;
    }
  }
  function triggerBurst(clientX, clientY) {
    if (reduce) return;
    if (typeof clientX === "number") {
      var r = canvas.getBoundingClientRect();
      var x = clientX - r.left;
      var y = clientY - r.top;
      if (x >= 0 && x <= r.width && y >= 0 && y <= r.height) setFocusTarget(x, y);
    }
    phase = "burst";
    phaseTime = 0;
    spawnBurst(focus);
  }

  function onPointerMove(e) {
    if (e.pointerType === "touch" && !pointer.touchDown) return;
    var r = canvas.getBoundingClientRect();
    var x = e.clientX - r.left;
    var y = e.clientY - r.top;
    if (x >= 0 && x <= r.width && y >= 0 && y <= r.height) {
      pointer.x = x;
      pointer.y = y;
      pointer.active = true;
      pointer.inside = true;
      setFocusTarget(x, y);
    } else {
      pointer.active = false;
      if (pointer.inside) {
        pointer.inside = false;
        if (phase !== "burst") resetFocusTarget();
      }
    }
  }
  function onPointerDown(e) {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    if (
      e.target &&
      e.target.closest &&
      e.target.closest("a, button, input, textarea, select, [role='button']")
    )
      return;
    var r = canvas.getBoundingClientRect();
    var x = e.clientX - r.left;
    var y = e.clientY - r.top;
    if (x < 0 || x > r.width || y < 0 || y > r.height) return;
    if (e.pointerType === "touch") pointer.touchDown = true;
    pointer.x = x;
    pointer.y = y;
    pointer.active = true;
    pointer.inside = true;
    setFocusTarget(x, y);
    triggerBurst(e.clientX, e.clientY);
  }
  function onPointerUp(e) {
    if (e.pointerType === "touch") {
      pointer.touchDown = false;
      pointer.active = false;
      pointer.inside = false;
      resetFocusTarget();
    }
  }
  function onLeave() {
    pointer.active = false;
    pointer.inside = false;
    if (phase !== "burst") resetFocusTarget();
  }
  window.addEventListener("pointermove", onPointerMove, { passive: true });
  window.addEventListener("pointerdown", onPointerDown, { passive: true });
  window.addEventListener("pointerup", onPointerUp, { passive: true });
  window.addEventListener("pointercancel", onPointerUp, { passive: true });
  window.addEventListener("blur", onLeave);
  document.documentElement.addEventListener("mouseleave", onLeave);

  /* ---------- drawing helpers ---------- */
  function prepareMasked(targetCtx, shade, mask, S) {
    targetCtx.globalCompositeOperation = "source-over";
    targetCtx.globalAlpha = 1;
    targetCtx.clearRect(0, 0, S, S);
    targetCtx.imageSmoothingEnabled = true;
    targetCtx.drawImage(shade, 0, 0, S, S);
    targetCtx.globalCompositeOperation = "destination-in";
    targetCtx.drawImage(mask, 0, 0, S, S);
    targetCtx.globalCompositeOperation = "source-over";
  }

  function drawLogoLayer(img, dx, dy, size, alpha, glow) {
    if (alpha <= 0.003) return;
    ctx.save();
    ctx.globalCompositeOperation = "source-over";
    ctx.globalAlpha = Math.min(1, alpha);
    if (glow > 0) {
      ctx.shadowColor = "rgba(40,84,184," + (0.55 * glow) + ")";
      ctx.shadowBlur = Math.max(6, logoSize * 0.055 * dpr);
    }
    ctx.drawImage(img, dx, dy, size, size);
    ctx.restore();
  }

  function drawLogoGather(center, logoAlpha, reveal) {
    var eRev = smoothstep(0, 1, clamp01(reveal));
    var fadeToHold = smoothstep(0.86, 1, eRev);
    if (fadeToHold < 0.999) {
      var fi = eRev * (revealMasks.frames - 1);
      var i0 = Math.floor(fi);
      var i1 = Math.min(revealMasks.frames - 1, i0 + 1);
      var frac = fi - i0;
      var S = sprite.size;
      var size = logoSize * (1 + 0.004 * Math.sin(time * 1.1) * eRev);
      var dx = center.x - size / 2;
      var dy = center.y - size / 2;
      prepareMasked(sprite.tempActx, sprite.shade, revealMasks.masks[i0], S);
      if (frac > 0.01 && i1 !== i0) {
        prepareMasked(sprite.tempBctx, sprite.shade, revealMasks.masks[i1], S);
      } else {
        frac = 0;
      }
      var baseAlpha = 0.86 * logoAlpha * (1 - fadeToHold);
      drawLogoLayer(sprite.tempA, dx, dy, size, baseAlpha * (1 - frac), logoAlpha);
      if (frac > 0) {
        drawLogoLayer(sprite.tempB, dx, dy, size, baseAlpha * frac, logoAlpha);
      }
    }
    if (fadeToHold > 0.001) {
      drawLogoHold(center, logoAlpha * fadeToHold, true);
    }
  }

  function drawLogoHold(center, logoAlpha, withGlint) {
    var S = sprite.size;
    var size = logoSize * (1 + 0.004 * Math.sin(time * 1.1));
    var dx = center.x - size / 2;
    var dy = center.y - size / 2;
    if (!withGlint) {
      drawLogoLayer(sprite.hold, dx, dy, size, 0.86 * logoAlpha, logoAlpha);
      return;
    }
    var g = sprite.glintCtx;
    g.globalCompositeOperation = "source-over";
    g.globalAlpha = 1;
    g.clearRect(0, 0, S, S);
    g.drawImage(sprite.hold, 0, 0);
    g.globalCompositeOperation = "source-atop";
    var travel = ((time * 0.09) % 1.8) - 0.4;
    var cx = travel * S;
    var cy = S * 0.5 + (cx - S * 0.5) * 0.62;
    var rg = g.createRadialGradient(cx, cy, 0, cx, cy, S * 0.26);
    rg.addColorStop(0, "rgba(200,226,255,0.22)");
    rg.addColorStop(0.45, "rgba(176,210,255,0.09)");
    rg.addColorStop(1, "rgba(150,195,255,0)");
    g.fillStyle = rg;
    g.fillRect(0, 0, S, S);
    g.globalCompositeOperation = "source-over";
    drawLogoLayer(sprite.glint, dx, dy, size, 0.86 * logoAlpha, logoAlpha);
  }

  function drawGreenBeadAt(center, logoScale, dotM, isHold, activeReduced) {
    if (dotM <= 0.004) return;
    var scale = mix(0.3, 1, dotM);
    if (isHold && !activeReduced) scale *= 1 + 0.035 * Math.sin(time * 2.8);
    var size = (2 * LOGO_DOT.r / 48) * logoScale * scale;
    var cx = center.x + ((LOGO_DOT.x - 24) / 48) * logoScale;
    var cy = center.y + ((LOGO_DOT.y - 24) / 48) * logoScale;
    ctx.save();
    ctx.globalCompositeOperation = "source-over";
    ctx.globalAlpha = Math.min(1, dotM);
    ctx.shadowColor = "rgba(38,186,92," + (0.5 * dotM) + ")";
    ctx.shadowBlur = Math.max(4, logoSize * 0.03 * dpr);
    ctx.drawImage(greenBead, cx - size / 2, cy - size / 2, size, size);
    ctx.restore();
  }

  function drawAura(center, strength) {
    if (strength <= 0.01) return;
    var rad = H * 0.46;
    var ag = ctx.createRadialGradient(center.x, center.y, 0, center.x, center.y, rad);
    ag.addColorStop(0, "rgba(34,70,170," + 0.15 * strength + ")");
    ag.addColorStop(0.45, "rgba(26,54,132," + 0.055 * strength + ")");
    ag.addColorStop(1, "rgba(14,30,84,0)");
    ctx.fillStyle = ag;
    ctx.beginPath();
    ctx.arc(center.x, center.y, rad, 0, TAU);
    ctx.fill();
  }

  function drawStreams(center, elapsed) {
    if (reduce || phase !== "gather") return;
    var progress = smoothstep(0, 1, clamp01((elapsed - 0.05) / 1.75));
    var alpha = smoothstep(0, 0.45, elapsed) * (1 - smoothstep(2.6, 3.3, elapsed)) * 0.9;
    if (alpha <= 0.003 || progress <= 0.002) return;
    var baseHalf = isMobile ? 20 : 32;
    var waveAmp = logoSize * (isMobile ? 0.07 : 0.1);
    for (var si = 0; si < STREAMS.length; si += 1) {
      var spec = STREAMS[si];
      var sx = spec.source[0] * W;
      var sy = spec.source[1] * H;
      var tx = center.x + spec.target.x * logoSize;
      var ty = center.y + spec.target.y * logoSize;
      var dx = tx - sx;
      var dy = ty - sy;
      var len = Math.hypot(dx, dy) || 1;
      var wobble = Math.sin(time * 0.5 + spec.seed * 4.0) * 0.03;
      var bow = (spec.bend + wobble) * len;
      var nx = -dy / len;
      var ny = dx / len;
      var p0x = sx;
      var p0y = sy;
      var p1x = sx + dx * 0.34 + nx * bow;
      var p1y = sy + dy * 0.34 + ny * bow;
      var p2x = sx + dx * 0.68 + nx * bow * 0.6;
      var p2y = sy + dy * 0.68 + ny * bow * 0.6;
      var p3x = tx;
      var p3y = ty;
      var n = Math.max(2, Math.ceil(STREAM_SEGMENTS * progress));
      var pts = [];
      for (var j = 0; j <= n; j += 1) {
        var t = (progress * j) / n;
        var mt = 1 - t;
        var x = mt * mt * mt * p0x + 3 * mt * mt * t * p1x + 3 * mt * t * t * p2x + t * t * t * p3x;
        var y = mt * mt * mt * p0y + 3 * mt * mt * t * p1y + 3 * mt * t * t * p2y + t * t * t * p3y;
        var txD = 3 * mt * mt * (p1x - p0x) + 6 * mt * t * (p2x - p1x) + 3 * t * t * (p3x - p2x);
        var tyD = 3 * mt * mt * (p1y - p0y) + 6 * mt * t * (p2y - p1y) + 3 * t * t * (p3y - p2y);
        var dLen = Math.hypot(txD, tyD) || 1;
        var perpX = -tyD / dLen;
        var perpY = txD / dLen;
        var wave =
          Math.sin(t * Math.PI * 2.0 + time * 0.65 + spec.seed * 6.0) *
          Math.sin(t * Math.PI) *
          waveAmp;
        x += perpX * wave;
        y += perpY * wave;
        var widthMod = 0.7 + 0.3 * Math.sin(t * 7.0 + time * 0.55 + spec.seed * 5.0);
        var taper = 0.6 + 0.4 * Math.sin(t * Math.PI);
        var headFade = smoothstep(0, 0.3, progress - t);
        pts.push({
          x: x,
          y: y,
          px: perpX,
          py: perpY,
          half: baseHalf * spec.width * widthMod * taper * headFade,
        });
      }
      // Soft multi-layer ribbon gives a smooth gaussian-like cross-section.
      ctx.globalCompositeOperation = "lighter";
      var layers = [
        [1.0, 44, 92, 212, 0.03],
        [0.78, 62, 110, 226, 0.032],
        [0.55, 86, 134, 240, 0.036],
        [0.34, 124, 164, 248, 0.042],
        [0.15, 178, 208, 255, 0.05],
      ];
      for (var li = 0; li < layers.length; li += 1) {
        var L = layers[li];
        var la = L[4] * alpha * (0.85 + 0.15 * Math.sin(time * 1.05 + spec.seed * 6.28 + li * 0.6));
        ctx.fillStyle = "rgba(" + L[1] + "," + L[2] + "," + L[3] + "," + la + ")";
        ctx.beginPath();
        for (var a1 = 0; a1 < pts.length; a1 += 1) {
          var pa = pts[a1];
          var w = pa.half * L[0];
          if (a1 === 0) ctx.moveTo(pa.x + pa.px * w, pa.y + pa.py * w);
          else ctx.lineTo(pa.x + pa.px * w, pa.y + pa.py * w);
        }
        for (var a2 = pts.length - 1; a2 >= 0; a2 -= 1) {
          var pb = pts[a2];
          var w2 = pb.half * L[0];
          ctx.lineTo(pb.x - pb.px * w2, pb.y - pb.py * w2);
        }
        ctx.closePath();
        ctx.fill();
      }
      // Slowly drifting flow highlights along the current.
      ctx.lineCap = "round";
      for (var di = 0; di < 2; di += 1) {
        var dashW = di === 0 ? Math.max(1.2, isMobile ? 1.4 : 1.8) : baseHalf * 0.32 * spec.width;
        var dashA = (di === 0 ? 0.16 : 0.035) * alpha;
        ctx.strokeStyle = "rgba(" + (di === 0 ? "190,220,255" : "140,180,255") + "," + dashA + ")";
        ctx.lineWidth = dashW;
        ctx.setLineDash(di === 0 ? [logoSize * 0.05, logoSize * 0.1] : [logoSize * 0.09, logoSize * 0.16]);
        ctx.lineDashOffset = -(time * logoSize * (di === 0 ? 0.17 : 0.12) + spec.seed * 120);
        ctx.beginPath();
        ctx.moveTo(pts[0].x, pts[0].y);
        for (var pi2 = 1; pi2 < pts.length; pi2 += 1) ctx.lineTo(pts[pi2].x, pts[pi2].y);
        ctx.stroke();
      }
      ctx.setLineDash([]);
      ctx.lineCap = "butt";
    }
  }

  function drawRipples(center, burstP) {
    if (burstP <= 0 || burstP >= 1) return;
    ctx.globalCompositeOperation = "lighter";
    for (var i = 0; i < 3; i += 1) {
      var rad = logoSize * (0.2 + burstP * 1.05 + i * 0.16);
      var a = (1 - burstP) * 0.34 / (1 + i * 0.7);
      ctx.strokeStyle = "rgba(88,145,255," + a + ")";
      ctx.lineWidth = Math.max(1.2, logoSize * 0.007);
      ctx.beginPath();
      ctx.arc(center.x, center.y, rad, 0, TAU);
      ctx.stroke();
      ctx.strokeStyle = "rgba(88,145,255," + a * 0.28 + ")";
      ctx.lineWidth = Math.max(4, logoSize * 0.03);
      ctx.stroke();
    }
  }

  function resize() {
    var r = canvas.getBoundingClientRect();
    W = Math.max(1, Math.round(r.width));
    H = Math.max(1, Math.round(r.height));
    isMobile = window.innerWidth < 768;
    dpr = Math.min(window.devicePixelRatio || 1, isMobile ? 1.5 : 1.75);
    canvas.width = Math.round(W * dpr);
    canvas.height = Math.round(H * dpr);
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    logoSize = Math.max(140, Math.min(isMobile ? W * 0.58 : W * 0.255, H * 0.42, 360));
    seedAmbient();
    if (!focusInit) {
      var a = getAnchor();
      focus.x = focus.tx = a.x;
      focus.y = focus.ty = a.y;
      focusInit = true;
    }
    if (pointer.active) setFocusTarget(pointer.x, pointer.y);
    else resetFocusTarget();
    if (reduce) {
      staticDirty = true;
      drawStatic();
    }
  }

  function draw(dt) {
    if (!sdfReady || !sprite) return;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, W, H);
    var activeReduced = reduce;
    if (!activeReduced) {
      time += dt;
      phaseTime += dt;
      if (phase === "gather" && phaseTime >= GATHER_SECONDS) {
        phase = "hold";
        phaseTime = 0;
      } else if (phase === "burst" && phaseTime >= BURST_SECONDS) {
        startGather();
      }
      var ease = 1 - Math.exp(-dt * 8.5);
      focus.x += (focus.tx - focus.x) * ease;
      focus.y += (focus.ty - focus.y) * ease;
    } else {
      if (!staticDirty) return;
      staticDirty = false;
      var a0 = getAnchor();
      focus.x = focus.tx = a0.x;
      focus.y = focus.ty = a0.y;
    }
    var center = { x: focus.x, y: focus.y };
    var isGather = !activeReduced && phase === "gather";
    var isHold = activeReduced || phase === "hold";
    var isBurst = !activeReduced && phase === "burst";
    var burstP = isBurst ? clamp01(phaseTime / BURST_SECONDS) : 0;

    ctx.globalCompositeOperation = "lighter";
    var auraStrength = activeReduced ? 0.7 : isGather ? smoothstep(0.1, 2.0, phaseTime) : isBurst ? 1 - burstP * 0.4 : 1;
    drawAura(center, auraStrength);

    // Ambient particles
    for (var ai = 0; ai < ambient.length; ai += 1) {
      var p = ambient[ai];
      if (!activeReduced) {
        p.x += p.vx * dt;
        p.y += p.vy * dt;
        if (p.x < -0.02) p.x = 1.02;
        else if (p.x > 1.02) p.x = -0.02;
        if (p.y < -0.02) p.y = 1.02;
        else if (p.y > 1.02) p.y = -0.02;
      }
      var tw = activeReduced ? 0.7 : 0.55 + 0.45 * Math.sin(time * p.speed + p.phase);
      var pa = p.alpha * tw * (activeReduced ? 0.6 : 1);
      if (pa <= 0.012) continue;
      ctx.globalAlpha = Math.min(1, pa);
      ctx.drawImage(blueSprite, p.x * W - p.size / 2, p.y * H - p.size / 2, p.size, p.size);
    }
    ctx.globalAlpha = 1;

    // Liquid streams
    if (isGather) drawStreams(center, phaseTime);

    // Green converging particles
    if (!activeReduced && (isGather || isBurst)) {
      for (var gpi = 0; gpi < greenParticles.length; gpi += 1) {
        var gp = greenParticles[gpi];
        var local;
        if (isGather) {
          local = clamp01((phaseTime - 0.9 - gp.delay * 0.4) / 1.7);
        } else {
          local = clamp01(burstP + (gpi / greenParticles.length) * 0.25);
        }
        var e = 1 - Math.pow(1 - local, 2.2);
        var ang = gp.angle + e * gp.turns * TAU;
        var radius = logoSize * gp.radius * (1 - e);
        var px = center.x + Math.cos(ang) * radius;
        var py = center.y + Math.sin(ang) * radius;
        var ga = isGather
          ? smoothstep(0, 0.16, local) * (1 - smoothstep(0.82, 1, local)) * 0.9
          : (1 - e) * 0.55;
        if (ga > 0.008) {
          var gs = gp.size * (0.7 + 0.3 * (1 - e));
          ctx.globalAlpha = Math.min(1, ga);
          ctx.drawImage(greenSprite, px - gs / 2, py - gs / 2, gs, gs);
        }
      }
      ctx.globalAlpha = 1;
    }

    // Burst droplets
    if (isBurst) {
      var drag = Math.pow(0.984, dt * 60);
      for (var bi2 = 0; bi2 < burstParticles.length; bi2 += 1) {
        var bp = burstParticles[bi2];
        if (bp.life <= 0) continue;
        bp.life -= dt;
        var f = Math.max(0, bp.life / bp.maxLife);
        if (f <= 0) continue;
        bp.x += bp.vx * dt;
        bp.y += bp.vy * dt;
        bp.vx *= drag;
        bp.vy *= drag;
        var bs = bp.size * (0.7 + 0.5 * f);
        ctx.globalAlpha = Math.min(1, Math.pow(f, 1.3));
        ctx.drawImage(bp.green ? greenSprite : blueSprite, bp.x - bs / 2, bp.y - bs / 2, bs, bs);
      }
      ctx.globalAlpha = 1;
    }

    // Logo
    var logoAlpha = activeReduced ? 1 : isBurst ? 1 - smoothstep(0, 0.38, phaseTime) : 1;
    if (isGather) {
      var reveal = smoothstep(0.15, 2.85, phaseTime);
      drawLogoGather(center, logoAlpha, reveal);
    } else if (isHold) {
      drawLogoHold(center, logoAlpha, !activeReduced);
    }

    // Green bead
    var dotM = 0;
    if (activeReduced) dotM = 1;
    else if (isGather) dotM = smoothstep(0, 1, smoothstep(2.35, 2.9, phaseTime));
    else if (isHold) dotM = 1;
    else if (isBurst) dotM = smoothstep(0, 1, 1 - smoothstep(0, 0.26, phaseTime));
    var beadScale = logoSize * (1 + 0.004 * Math.sin(time * 1.1) * (isHold ? 1 : 0));
    drawGreenBeadAt(center, beadScale, dotM, isHold, activeReduced);

    // Click ripple
    if (isBurst) drawRipples(center, burstP);

    ctx.globalCompositeOperation = "source-over";
    ctx.globalAlpha = 1;
  }

  function drawStatic() {
    staticDirty = true;
    draw(0);
  }

  function step(now) {
    if (!running) return;
    raf = requestAnimationFrame(step);
    if (!inView || document.hidden) {
      last = now;
      return;
    }
    var dt = Math.min(0.1, Math.max(0, (now - last) / 1000));
    last = now;
    draw(dt);
  }
  function start() {
    if (running || reduce) return;
    running = true;
    last = performance.now();
    raf = requestAnimationFrame(step);
  }
  function stop() {
    running = false;
    if (raf) cancelAnimationFrame(raf);
    raf = 0;
  }

  var rt = 0;
  window.addEventListener(
    "resize",
    function () {
      clearTimeout(rt);
      rt = setTimeout(resize, 120);
    },
    { passive: true }
  );

  try {
    var mq = window.matchMedia("(prefers-reduced-motion: reduce)");
    var onMotion = function (e) {
      reduce = e.matches;
      staticDirty = true;
      if (reduce) {
        stop();
        resize();
        drawStatic();
      } else {
        var a = getAnchor();
        focus.x = focus.tx = a.x;
        focus.y = focus.ty = a.y;
        startGather();
        start();
      }
    };
    if (mq.addEventListener) mq.addEventListener("change", onMotion);
    else if (mq.addListener) mq.addListener(onMotion);
  } catch (e) {}

  if ("IntersectionObserver" in window) {
    var vis = new IntersectionObserver(
      function (entries) {
        entries.forEach(function (en) {
          inView = en.isIntersecting;
          if (inView && !reduce) start();
          else stop();
        });
      },
      { threshold: 0.02 }
    );
    vis.observe(canvas);
  }
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) stop();
    else if (!reduce) start();
  });

  resize();
  if (reduce) drawStatic();
  else {
    draw(0);
    start();
  }
})();
