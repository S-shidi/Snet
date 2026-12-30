/* Snet hero — dependency-free Canvas2D implementation.
   Clear water streams flow into the connected strokes of the exact Snet
   glyph; a geodesic arrival map floods each stroke from its own inlet so the
   logo is formed by the arriving water. The streams and the finished glyph
   share one transparent-water look (Fresnel meniscus, caustics, refraction
   highlights). Pointer movement drags the center with inertia; clicking
   sends out a ripple, splashes the water apart and regathers it. */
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
  var ARRIVAL_SENTINEL = 4.1;

  var GATHER_SECONDS = 6.15;
  var BURST_SECONDS = 0.95;
  var STREAM_SEGMENTS = 44;

  /* Three main currents: the top one forks into two rivulets near the glyph. */
  var STREAMS = [
    { group: "top", forkS: 0.58, source: [0.64, -0.07], anchor: [16.2, 9.6], arrive: 1.7, finish: 5.35, width: 0.86, seed: 0.17, bend: 0.1, branchBend: 0.1 },
    { group: "top", forkS: 0.58, source: [0.64, -0.07], anchor: [27.6, 7.4], arrive: 1.7, finish: 5.35, width: 0.86, seed: 0.43, bend: 0.1, branchBend: -0.08 },
    { group: "right", forkS: 0, source: [1.04, 0.22], anchor: [38.8, 24.5], arrive: 1.82, finish: 5.42, width: 1.15, seed: 0.71, bend: 0.12, branchBend: 0 },
    { group: "bottom", forkS: 0, source: [0.78, 1.08], anchor: [19.4, 41.2], arrive: 1.92, finish: 5.62, width: 1.2, seed: 0.89, bend: 0.12, branchBend: 0 },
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
  var magnet = { x: 0, y: 0, strength: 0, init: false };
  var emitInit = false;
  var lastEmitX = 0;
  var lastEmitY = 0;
  var trailCursor = 0;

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
  function cubicPoint(seg, t) {
    var mt = 1 - t;
    var a = mt * mt * mt;
    var b = 3 * mt * mt * t;
    var c = 3 * mt * t * t;
    var e = t * t * t;
    return {
      x: a * seg[0] + b * seg[2] + c * seg[4] + e * seg[6],
      y: a * seg[1] + b * seg[3] + c * seg[5] + e * seg[7],
    };
  }

  /* ---------- precomputed smooth noise table ---------- */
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
  var TABLE_SIZE = 256;
  var TABLE_SCALE = 20; // table covers world [0, 12.8)
  var noiseTable = new Float32Array(TABLE_SIZE * TABLE_SIZE);
  for (var tnY = 0; tnY < TABLE_SIZE; tnY += 1) {
    for (var tnX = 0; tnX < TABLE_SIZE; tnX += 1) {
      noiseTable[tnY * TABLE_SIZE + tnX] = fbm(tnX / TABLE_SCALE, tnY / TABLE_SCALE);
    }
  }
  function tableNoise(x, y) {
    var fx = Math.max(0, Math.min(TABLE_SIZE - 1.001, x * TABLE_SCALE));
    var fy = Math.max(0, Math.min(TABLE_SIZE - 1.001, y * TABLE_SCALE));
    var x0 = Math.floor(fx);
    var y0 = Math.floor(fy);
    var x1 = Math.min(TABLE_SIZE - 1, x0 + 1);
    var y1 = Math.min(TABLE_SIZE - 1, y0 + 1);
    var tx = fx - x0;
    var ty = fy - y0;
    var a = noiseTable[y0 * TABLE_SIZE + x0];
    var b = noiseTable[y0 * TABLE_SIZE + x1];
    var c = noiseTable[y1 * TABLE_SIZE + x0];
    var d = noiseTable[y1 * TABLE_SIZE + x1];
    return (a * (1 - tx) + b * tx) * (1 - ty) + (c * (1 - tx) + d * tx) * ty;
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

    var chamfer = function (zeroInside) {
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
    };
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

  /* ---------- arrival map: water floods each stroke from its inlet ---------- */
  function buildArrival(sdf, size) {
    var n = size * size;
    var unit = 48 / size;
    var mask = new Uint8Array(n);
    for (var y = 0; y < size; y += 1) {
      for (var x = 0; x < size; x += 1) {
        if (sdfSample(sdf, (x + 0.5) / size, (y + 0.5) / size) > 0.02) mask[y * size + x] = 1;
      }
    }
    var comp = new Int16Array(n);
    for (var ci = 0; ci < n; ci += 1) comp[ci] = -1;
    var comps = [];
    for (var i = 0; i < n; i += 1) {
      if (!mask[i] || comp[i] >= 0) continue;
      var id = comps.length;
      var pixels = [];
      var stack = [i];
      comp[i] = id;
      while (stack.length) {
        var q = stack.pop();
        pixels.push(q);
        var qx = q % size;
        var qy = (q - qx) / size;
        for (var dy = -1; dy <= 1; dy += 1) {
          for (var dx = -1; dx <= 1; dx += 1) {
            if (!dx && !dy) continue;
            var nx = qx + dx;
            var ny = qy + dy;
            if (nx < 0 || ny < 0 || nx >= size || ny >= size) continue;
            var j = ny * size + nx;
            if (mask[j] && comp[j] < 0) {
              comp[j] = id;
              stack.push(j);
            }
          }
        }
      }
      comps.push(pixels);
    }

    var used = {};
    var inletPx = [];
    for (var s = 0; s < STREAMS.length; s += 1) {
      var ax = STREAMS[s].anchor[0];
      var ay = STREAMS[s].anchor[1];
      var best = null;
      for (var c = 0; c < comps.length; c += 1) {
        if (used[c]) continue;
        var bd = 1e18;
        var bp = -1;
        var cps = comps[c];
        for (var k = 0; k < cps.length; k += 1) {
          var cp = cps[k];
          var cx = cp % size;
          var cy = (cp - cx) / size;
          var ddx = (cx + 0.5) * unit - ax;
          var ddy = (cy + 0.5) * unit - ay;
          var d2 = ddx * ddx + ddy * ddy;
          if (d2 < bd) {
            bd = d2;
            bp = cp;
          }
        }
        if (!best || bd < best.d) best = { comp: c, px: bp, d: bd };
      }
      if (!best) break;
      used[best.comp] = true;
      inletPx.push(best.px);
    }

    var arrival = new Float32Array(n);
    for (var q0 = 0; q0 < n; q0 += 1) arrival[q0] = ARRIVAL_SENTINEL;
    var inlets = [];
    var finishes = [];
    var endpoints = [];

    for (var si = 0; si < inletPx.length; si += 1) {
      var spec = STREAMS[si];
      var start = inletPx[si];
      var compId = comp[start];
      var sx = start % size;
      var sy = (start - sx) / size;
      inlets.push([(sx + 0.5) * unit, (sy + 0.5) * unit]);

      var dist = new Float32Array(n);
      for (var di = 0; di < n; di += 1) dist[di] = 1e9;
      var heapK = [];
      var heapV = [];
      var push = function (key, val) {
        var idx = heapK.length;
        heapK.push(key);
        heapV.push(val);
        while (idx > 0) {
          var par = (idx - 1) >> 1;
          if (heapK[par] <= heapK[idx]) break;
          var tk = heapK[par];
          heapK[par] = heapK[idx];
          heapK[idx] = tk;
          var tv = heapV[par];
          heapV[par] = heapV[idx];
          heapV[idx] = tv;
          idx = par;
        }
      };
      var pop = function () {
        var pk = heapK[0];
        var pv = heapV[0];
        var lk = heapK.pop();
        var lv = heapV.pop();
        if (heapK.length) {
          heapK[0] = lk;
          heapV[0] = lv;
          var idx2 = 0;
          for (;;) {
            var l = idx2 * 2 + 1;
            var r = l + 1;
            var m = idx2;
            if (l < heapK.length && heapK[l] < heapK[m]) m = l;
            if (r < heapK.length && heapK[r] < heapK[m]) m = r;
            if (m === idx2) break;
            var tk2 = heapK[m];
            heapK[m] = heapK[idx2];
            heapK[idx2] = tk2;
            var tv2 = heapV[m];
            heapV[m] = heapV[idx2];
            heapV[idx2] = tv2;
            idx2 = m;
          }
        }
        return [pk, pv];
      };
      dist[start] = 0;
      push(0, start);
      while (heapK.length) {
        var popped = pop();
        var pd = popped[0];
        var pq = popped[1];
        if (pd > dist[pq] + 1e-5) continue;
        var pxq = pq % size;
        var pyq = (pq - pxq) / size;
        for (var ddy2 = -1; ddy2 <= 1; ddy2 += 1) {
          for (var ddx2 = -1; ddx2 <= 1; ddx2 += 1) {
            if (!ddx2 && !ddy2) continue;
            var nxx = pxq + ddx2;
            var nyy = pyq + ddy2;
            if (nxx < 0 || nyy < 0 || nxx >= size || nyy >= size) continue;
            var jj = nyy * size + nxx;
            if (comp[jj] !== compId) continue;
            var nd = pd + (ddx2 && ddy2 ? 1.41421356 : 1);
            if (nd < dist[jj]) {
              dist[jj] = nd;
              push(nd, jj);
            }
          }
        }
      }
      var cps2 = comps[compId];
      var maxD = 1e-6;
      var farPx = start;
      for (var m1 = 0; m1 < cps2.length; m1 += 1) {
        if (dist[cps2[m1]] > maxD) {
          maxD = dist[cps2[m1]];
          farPx = cps2[m1];
        }
      }
      endpoints.push([((farPx % size) + 0.5) * unit, (Math.floor(farPx / size) + 0.5) * unit]);
      var fillDur = Math.max(0.5, spec.finish - spec.arrive);
      var maxArr = spec.arrive;
      for (var m2 = 0; m2 < cps2.length; m2 += 1) {
        var q2 = cps2[m2];
        var gn = dist[q2] / maxD;
        var qx2 = q2 % size;
        var qy2 = (q2 - qx2) / size;
        var bx = (qx2 + 0.5) * unit;
        var by = (qy2 + 0.5) * unit;
        var rough = (fbm(bx * 0.26 + spec.seed * 5.3, by * 0.26 + spec.seed * 2.1) - 0.5) * 0.36;
        var tt = gn * fillDur + rough * Math.min(1, gn * 5);
        var arr = spec.arrive + Math.max(0, Math.min(fillDur + 0.22, tt));
        arrival[q2] = arr;
        if (arr > maxArr) maxArr = arr;
      }
      finishes.push(maxArr);
    }

    for (var pass2 = 0; pass2 < 4; pass2 += 1) {
      var src = arrival.slice();
      for (var yy = 1; yy < size - 1; yy += 1) {
        for (var xx = 1; xx < size - 1; xx += 1) {
          var ii = yy * size + xx;
          if (src[ii] < ARRIVAL_SENTINEL) continue;
          var sum = 0;
          var cnt = 0;
          for (var ddy3 = -1; ddy3 <= 1; ddy3 += 1) {
            for (var ddx3 = -1; ddx3 <= 1; ddx3 += 1) {
              if (!ddx3 && !ddy3) continue;
              var vv = src[ii + ddy3 * size + ddx3];
              if (vv < ARRIVAL_SENTINEL) {
                sum += vv;
                cnt += 1;
              }
            }
          }
          if (cnt) arrival[ii] = sum / cnt;
        }
      }
    }
    return { size: size, arrival: arrival, inlets: inlets, finishes: finishes, endpoints: endpoints };
  }

  /* ---------- glyph data ---------- */
  var sdf = createSdf(isMobile ? 192 : 256);
  var maskSize = isMobile ? 144 : 176;
  var arrivalInfo = buildArrival(sdf, maskSize);

  function buildRevealFrames() {
    var size = maskSize;
    var frames = isMobile ? 30 : 40;
    var n = size * size;
    var unit = 48 / size;
    var distArr = new Float32Array(n);
    var edgeArr = new Float32Array(n);
    for (var y = 0; y < size; y += 1) {
      for (var x = 0; x < size; x += 1) {
        var u = (x + 0.5) / size;
        var v = (y + 0.5) / size;
        var i = y * size + x;
        var dd = sdfSample(sdf, u, v);
        distArr[i] = dd;
        edgeArr[i] = smoothstep(-0.24, 0.38, dd);
      }
    }
    var masks = [];
    for (var k = 0; k < frames; k += 1) {
      var t = (k / (frames - 1)) * GATHER_SECONDS;
      var c = document.createElement("canvas");
      c.width = c.height = size;
      var g = c.getContext("2d");
      var data = g.createImageData(size, size);
      var d = data.data;
      for (var yy = 0; yy < size; yy += 1) {
        for (var xx = 0; xx < size; xx += 1) {
          var idx = yy * size + xx;
          var px = (xx + 0.5) / size - 0.5;
          var py = (yy + 0.5) / size - 0.5;
          var nx = px * 6.2 + t * 0.05 + 6;
          var ny = py * 6.2 - t * 0.035 + 6;
          var fn = tableNoise(nx, ny);
          var dt = t - arrivalInfo.arrival[idx];
          var wetRaw = smoothstep(-0.24, 0.24, dt + (fn - 0.5) * 0.42);
          var a = wetRaw * edgeArr[idx];
          d[idx * 4] = 255;
          d[idx * 4 + 1] = 255;
          d[idx * 4 + 2] = 255;
          d[idx * 4 + 3] = a * 255;
        }
      }
      g.putImageData(data, 0, 0);
      masks.push(c);
    }
    return { masks: masks, frames: frames };
  }

  /* ---------- water shading (mirrors the WebGL liquid colour) ---------- */
  var WATER_ALPHA = 0.81;
  var REFR_BASE = [0.024, 0.034, 0.058];
  var LDIR = (function () {
    var l = Math.hypot(-0.42, -0.58, 0.7);
    return [-0.42 / l, -0.58 / l, 0.7 / l];
  })();
  var HDIR = (function () {
    var x = LDIR[0];
    var y = LDIR[1];
    var z = LDIR[2] + 1;
    var l = Math.hypot(x, y, z);
    return [x / l, y / l, z / l];
  })();
  var LXY = (function () {
    var l = Math.hypot(-0.42, -0.58);
    return [-0.42 / l, -0.58 / l];
  })();
  var BOUNCE = (function () {
    var l = Math.hypot(0.4, 0.66, 0.5);
    return [0.4 / l, 0.66 / l, 0.5 / l];
  })();

  function shadeLiquid(ix, iy, d, nFlow) {
    var zc = 1 - Math.pow(1 - d, 2.0);
    var hc = Math.sqrt(Math.max(0, 1 - zc * zc));
    var wa = (tableNoise(4.0 + ix * 1.6, 6.0 + iy * 1.6) - 0.5) * 0.75;
    var cw = Math.cos(wa);
    var sw = Math.sin(wa);
    var rx = ix * cw - iy * sw;
    var ry = ix * sw + iy * cw;
    var nx = -rx * hc;
    var ny = -ry * hc;
    var nz = zc + 0.06;
    var nl = Math.hypot(nx, ny, nz) || 1;
    nx /= nl;
    ny /= nl;
    nz /= nl;
    var ndl = Math.max(0, nx * LDIR[0] + ny * LDIR[1] + nz * LDIR[2]);
    var ndh = Math.max(0, nx * HDIR[0] + ny * HDIR[1] + nz * HDIR[2]);
    var invZ = 1 - Math.max(0, Math.min(1, nz));
    var soft = Math.pow(invZ, 1.6);
    var glintPatch = smoothstep(0.22, 0.72, nFlow);
    var local = 0.5 + 0.7 * nFlow;

    var r = REFR_BASE[0] * 0.96 + 0.004 * (0.08 + 0.24 * d);
    var g = REFR_BASE[1] * 0.99 + 0.008 * (0.08 + 0.24 * d);
    var b = REFR_BASE[2] * 1.03 + 0.016 * (0.08 + 0.24 * d);
    // soft inner volume gradient (no silhouette line)
    var vol = soft * 0.078;
    r += 0.42 * vol;
    g += 0.58 * vol;
    b += 0.85 * vol;

    // broad, low-intensity highlights
    var specSoft = Math.pow(ndh, 7) * 0.065 + Math.pow(ndh, 16) * 0.13 * glintPatch;
    var specSpark = Math.pow(ndh, 44) * 0.34 * (0.3 + 0.7 * glintPatch);
    var spec = specSoft + specSpark;
    r += 0.92 * spec;
    g += 0.96 * spec;
    b += 1.0 * spec;

    // soft caustic lobe
    var side = Math.max(0, ix * LXY[0] + iy * LXY[1]);
    var band = Math.exp(-Math.pow((d - 0.5) * 2.2, 2));
    var flowSeed = ix * 3 + iy * 2;
    var shim = 0.7 + 0.3 * Math.sin(flowSeed * 6 + d * 4);
    var caus = side * side * band * 0.4 * shim * (0.5 + 0.5 * local);
    r += 0.42 * caus;
    g += 0.58 * caus;
    b += 0.85 * caus;

    // faint internal caustic filaments
    var cweb = smoothstep(0.72, 0.9, tableNoise(5.0 + (ix + 1) * 2.0, 4.0 + (iy + 1) * 2.0));
    var cband = smoothstep(0.15, 0.55, d) * (1 - smoothstep(0.75, 1.0, d));
    var cw2 = cweb * cband * 0.085;
    r += 0.26 * cw2;
    g += 0.42 * cw2;
    b += 0.72 * cw2;

    var bounceD = Math.max(0, nx * BOUNCE[0] + ny * BOUNCE[1] + nz * BOUNCE[2]);
    var bounce = Math.pow(bounceD, 9) * 0.035;
    r += 0.32 * bounce;
    g += 0.5 * bounce;
    b += 0.86 * bounce;

    return [r, g, b];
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
    var sd = sImg.data;
    var hd = hImg.data;
    var st = 2.2 / sdf.size;
    for (var y = 0; y < S; y += 1) {
      for (var x = 0; x < S; x += 1) {
        var u = (x + 0.5) / S;
        var v = (y + 0.5) / S;
        var dist = sdfSample(sdf, u, v);
        var gx = sdfSample(sdf, u + st, v) - sdfSample(sdf, u - st, v);
        var gy = sdfSample(sdf, u, v + st) - sdfSample(sdf, u, v - st);
        var gl = Math.hypot(gx, gy);
        var ix = 0;
        var iy = 0;
        if (gl > 1e-5) {
          ix = gx / gl;
          iy = gy / gl;
        }
        var d = Math.max(0, Math.min(1.55, dist)) / 1.55;
        var px = u - 0.5;
        var py = v - 0.5;
        var nFlow = tableNoise(px * 5.2 + 6, py * 5.2 + 6);
        var c = shadeLiquid(ix, iy, d, nFlow);
        var idx = (y * S + x) * 4;
        var r = Math.max(0, Math.min(1, c[0])) * 255;
        var g = Math.max(0, Math.min(1, c[1])) * 255;
        var b = Math.max(0, Math.min(1, c[2])) * 255;
        sd[idx] = r;
        sd[idx + 1] = g;
        sd[idx + 2] = b;
        sd[idx + 3] = 255;
        hd[idx] = r;
        hd[idx + 1] = g;
        hd[idx + 2] = b;
        hd[idx + 3] = smoothstep(-0.24, 0.38, dist) * 255;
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
    for (var y = 0; y < S; y += 1) {
      for (var x = 0; x < S; x += 1) {
        var qx = ((x + 0.5) / S - 0.5) * 2;
        var qy = ((y + 0.5) / S - 0.5) * 2;
        var ql = Math.hypot(qx, qy);
        var a = 1 - smoothstep(0.9, 1.02, ql);
        var qlc = Math.min(1, ql);
        var nx = qx;
        var ny = qy;
        var nz = Math.sqrt(Math.max(0, 1 - qlc * qlc)) + 0.08;
        var nl = Math.hypot(nx, ny, nz) || 1;
        nx /= nl;
        ny /= nl;
        nz /= nl;
        var ndl = Math.max(0, nx * LDIR[0] + ny * LDIR[1] + nz * LDIR[2]);
        var ndh = Math.max(0, nx * HDIR[0] + ny * HDIR[1] + nz * HDIR[2]);
        var fres = Math.pow(1 - Math.max(0, Math.min(1, nz)), 1.6);
        var spec = Math.pow(ndh, 6) * 0.075 + Math.pow(ndh, 14) * 0.15 + Math.pow(ndh, 52) * 0.34;
        var r = REFR_BASE[0] * 0.58 + 0.012 * (0.2 + 0.7 * qlc) + 0.024 * (0.3 + 0.7 * (1 - qlc)) + 0.45 * fres * (0.5 + 0.28 * ndl) + 0.94 * spec;
        var g2 = REFR_BASE[1] * 0.94 + 0.06 * (0.2 + 0.7 * qlc) + 0.096 * (0.3 + 0.7 * (1 - qlc)) + 0.85 * fres * (0.5 + 0.28 * ndl) + 0.98 * spec;
        var b = REFR_BASE[2] * 0.72 + 0.034 * (0.2 + 0.7 * qlc) + 0.054 * (0.3 + 0.7 * (1 - qlc)) + 0.6 * fres * (0.5 + 0.28 * ndl) + 0.95 * spec;
        var side = Math.max(0, -qx * LXY[0] - qy * LXY[1]);
        var band = Math.exp(-Math.pow((qlc - 0.66) * 2.6, 2));
        var caus = side * side * band * 0.36 * (0.72 + 0.28 * Math.sin(qlc * 4));
        r += 0.4 * caus;
        g2 += 0.8 * caus;
        b += 0.55 * caus;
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

  var revealFrames = buildRevealFrames();
  var sprite = buildLogoSprite();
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
  var blueSprite = buildParticleSprite(110, 155, 235, 48);
  var paleSprite = buildParticleSprite(192, 212, 255, 48);
  var greenSprite = buildParticleSprite(110, 222, 148, 48);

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

  var streams = STREAMS.map(function (baseSpec, idx) {
    var inlet = arrivalInfo.inlets[idx] || [24, 24];
    return {
      group: baseSpec.group,
      forkS: baseSpec.forkS,
      source: baseSpec.source,
      target: { x: (inlet[0] - 24) / 48, y: (inlet[1] - 24) / 48 },
      arrive: baseSpec.arrive,
      finish: arrivalInfo.finishes[idx] || baseSpec.finish,
      width: baseSpec.width,
      seed: baseSpec.seed,
      bend: baseSpec.bend,
      branchBend: baseSpec.branchBend,
    };
  });
  var endpointOffsets = [];
  for (var eo = 0; eo < 4; eo += 1) {
    var epBox = arrivalInfo.endpoints[eo] || [24, 24];
    endpointOffsets.push({ x: (epBox[0] - 24) / 48, y: (epBox[1] - 24) / 48 });
  }

  /* ---------- ambient / green / burst particles ---------- */
  var ambient = [];
  function seedAmbient() {
    var target = reduce ? 46 : isMobile ? 76 : 168;
    ambient.length = 0;
    for (var i = 0; i < target; i += 1) {
      var big = Math.random() < 0.22;
      var roll = Math.random();
      var color = roll < 0.74 ? 0 : roll < 0.92 ? 1 : 2;
      var bvx = (Math.random() - 0.5) * 0.008;
      var bvy = (Math.random() - 0.5) * 0.006;
      ambient.push({
        x: Math.random(),
        y: Math.random(),
        vx: bvx,
        vy: bvy,
        bvx: bvx,
        bvy: bvy,
        wander: 0.35 + Math.random() * 0.65,
        phase: Math.random() * TAU,
        twSpeed: 0.35 + Math.random() * 0.8,
        size: big ? 7.0 + Math.random() * 4.0 : 3.2 + Math.random() * 2.8,
        alpha: big ? 0.16 + Math.random() * 0.14 : 0.3 + Math.random() * 0.3,
        color: color,
        swirl: Math.random(),
        swirlDir: Math.random() < 0.5 ? 1 : -1,
        fadeIn: 1,
        dead: false,
        respawn: 0,
      });
    }
  }
  function spawnAmbient(p, away) {
    var tries = 0;
    do {
      p.x = 0.03 + Math.random() * 0.94;
      p.y = 0.04 + Math.random() * 0.92;
      tries += 1;
    } while (
      away &&
      magnet.init &&
      tries < 8 &&
      Math.hypot((p.x - magnet.x) * W, (p.y - magnet.y) * H) < (isMobile ? 120 : 225) * 1.25
    );
    p.vx = (Math.random() - 0.5) * 0.008;
    p.vy = (Math.random() - 0.5) * 0.006;
    p.bvx = (Math.random() - 0.5) * 0.008;
    p.bvy = (Math.random() - 0.5) * 0.006;
    p.phase = Math.random() * TAU;
    p.fadeIn = 0;
    p.dead = false;
    p.respawn = 0;
  }
  seedAmbient();

  var greenParticles = [];
  for (var gi = 0; gi < (isMobile ? 36 : 56); gi += 1) {
    greenParticles.push({
      angle: Math.random() * TAU,
      radius: 0.32 + Math.random() * 0.36,
      delay: Math.random() * 0.65,
      turns: 0.55 + Math.random() * 0.9,
      size: 4.5 + Math.random() * 4.5,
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
      size: 5,
      green: false,
    });
  }

  var trailParticles = [];
  for (var ti = 0; ti < (isMobile ? 36 : 72); ti += 1) {
    trailParticles.push({
      active: false,
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      life: 0,
      maxLife: 1,
      age: 0,
      size: 5,
      alpha: 0.6,
      color: 1,
      swirlDir: 1,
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
      var speed = logoSize * (0.36 + Math.random() * 0.84);
      var swirl = (Math.random() - 0.5) * 0.22;
      p.x = x;
      p.y = y;
      p.vx = (dx / len) * speed + (-dy / len) * speed * swirl;
      p.vy = (dy / len) * speed + (dx / len) * speed * swirl;
      p.maxLife = 0.62 + Math.random() * 0.45;
      p.life = p.maxLife;
      p.size = 5 + Math.random() * 5;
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
    if (e.target && e.target.closest && e.target.closest("a, button, input, textarea, select, [role='button']")) return;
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
      ctx.shadowColor = "rgba(52,102,200," + 0.32 * glow + ")";
      ctx.shadowBlur = Math.max(5, logoSize * 0.044 * dpr);
    }
    ctx.drawImage(img, dx, dy, size, size);
    ctx.restore();
  }

  function drawLogoHold(center, logoAlpha, withGlint) {
    var S = sprite.size;
    var size = logoSize * (1 + 0.0035 * Math.sin(time * 1.05));
    var dx = center.x - size / 2;
    var dy = center.y - size / 2;
    var base = WATER_ALPHA * logoAlpha;
    if (!withGlint) {
      drawLogoLayer(sprite.hold, dx, dy, size, base, logoAlpha);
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
    rg.addColorStop(0, "rgba(210,232,255,0.15)");
    rg.addColorStop(0.45, "rgba(180,212,255,0.065)");
    rg.addColorStop(1, "rgba(150,195,255,0)");
    g.fillStyle = rg;
    g.fillRect(0, 0, S, S);
    g.globalCompositeOperation = "source-over";
    drawLogoLayer(sprite.glint, dx, dy, size, base, logoAlpha);
  }

  function drawLogoGather(center, logoAlpha, elapsed) {
    var toHold = smoothstep(GATHER_SECONDS - 0.5, GATHER_SECONDS - 0.08, elapsed);
    if (toHold < 0.999) {
      var fi = clamp01(elapsed / GATHER_SECONDS) * (revealFrames.frames - 1);
      var i0 = Math.floor(fi);
      var i1 = Math.min(revealFrames.frames - 1, i0 + 1);
      var frac = fi - i0;
      var S = sprite.size;
      var size = logoSize * (1 + 0.0035 * Math.sin(time * 1.05));
      var dx = center.x - size / 2;
      var dy = center.y - size / 2;
      prepareMasked(sprite.tempActx, sprite.shade, revealFrames.masks[i0], S);
      if (frac > 0.01 && i1 !== i0) {
        prepareMasked(sprite.tempBctx, sprite.shade, revealFrames.masks[i1], S);
      } else {
        frac = 0;
      }
      var base = WATER_ALPHA * logoAlpha * (1 - toHold);
      drawLogoLayer(sprite.tempA, dx, dy, size, base * (1 - frac), logoAlpha);
      if (frac > 0) {
        drawLogoLayer(sprite.tempB, dx, dy, size, base * frac, logoAlpha);
      }
    }
    if (toHold > 0.001) {
      drawLogoHold(center, logoAlpha * toHold, !reduce);
    }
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
    ctx.globalAlpha = Math.min(1, dotM * 0.81);
    ctx.shadowColor = "rgba(38,186,92," + 0.34 * dotM + ")";
    ctx.shadowBlur = Math.max(4, logoSize * 0.028 * dpr);
    ctx.drawImage(greenBead, cx - size / 2, cy - size / 2, size, size);
    ctx.restore();
  }

  function drawAura(center, strength) {
    if (strength <= 0.01) return;
    var rad = H * 0.46;
    var ag = ctx.createRadialGradient(center.x, center.y, 0, center.x, center.y, rad);
    ag.addColorStop(0, "rgba(32,62,140," + 0.09 * strength + ")");
    ag.addColorStop(0.45, "rgba(24,48,112," + 0.034 * strength + ")");
    ag.addColorStop(1, "rgba(12,26,70,0)");
    ctx.fillStyle = ag;
    ctx.beginPath();
    ctx.arc(center.x, center.y, rad, 0, TAU);
    ctx.fill();
  }

  function drawStreams(center, elapsed) {
    if (reduce || phase !== "gather") return;
    for (var ti = 0; ti < streams.length; ti += 1) {
      var st = streams[ti];
      st._tx = center.x + st.target.x * logoSize;
      st._ty = center.y + st.target.y * logoSize;
    }
    var baseHalf = isMobile ? 22 : 34;
    var waveAmp = logoSize * (isMobile ? 0.06 : 0.085);
    ctx.globalCompositeOperation = "lighter";
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    for (var si = 0; si < streams.length; si += 1) {
      var spec = streams[si];
      var progress = smoothstep(0, 1, clamp01((elapsed - 0.08) / Math.max(0.25, spec.arrive - 0.08)));
      var tailS = smoothstep(spec.finish - 1.35, spec.finish, elapsed);
      if (progress <= tailS + 0.004) continue;
      var sx = spec.source[0] * W;
      var sy = spec.source[1] * H;
      var tx = spec._tx;
      var ty = spec._ty;
      var wobble = Math.sin(time * 0.35 + spec.seed * 4.0) * 0.022;
      var makeSeg = function (ax, ay, bx, by, bend) {
        var dx = bx - ax;
        var dy = by - ay;
        var len = Math.hypot(dx, dy) || 1;
        var nx = -dy / len;
        var ny = dx / len;
        var bow = (bend + wobble) * len;
        return [
          ax, ay,
          ax + dx * 0.34 + nx * bow, ay + dy * 0.34 + ny * bow,
          ax + dx * 0.68 + nx * bow * 0.6, ay + dy * 0.68 + ny * bow * 0.6,
          bx, by,
        ];
      };
      var segTrunk = null;
      var segBranch;
      if (spec.forkS > 0) {
        var sib = null;
        for (var k = 0; k < streams.length; k += 1) {
          if (streams[k] !== spec && streams[k].group === spec.group) sib = streams[k];
        }
        var otx = sib ? sib._tx : tx;
        var oty = sib ? sib._ty : ty;
        var mx = (tx + otx) * 0.5;
        var my = (ty + oty) * 0.5;
        var fx = sx + (mx - sx) * spec.forkS;
        var fy = sy + (my - sy) * spec.forkS;
        segTrunk = makeSeg(sx, sy, fx, fy, spec.bend * 0.55);
        segBranch = makeSeg(fx, fy, tx, ty, spec.branchBend);
      } else {
        segBranch = makeSeg(sx, sy, tx, ty, spec.bend);
      }
      var pointAt = function (sv) {
        var cs = clamp01(sv);
        if (segTrunk) {
          if (cs <= spec.forkS) return cubicPoint(segTrunk, cs / Math.max(0.001, spec.forkS));
          return cubicPoint(segBranch, (cs - spec.forkS) / Math.max(0.001, 1 - spec.forkS));
        }
        return cubicPoint(segBranch, cs);
      };
      var pts = [];
      var span = progress - tailS;
      for (var j = 0; j <= STREAM_SEGMENTS; j += 1) {
        var sv = tailS + (span * j) / STREAM_SEGMENTS;
        var pt = pointAt(sv);
        var pa = pointAt(Math.max(0, sv - 0.004));
        var pb = pointAt(Math.min(1, sv + 0.004));
        var txD = pb.x - pa.x;
        var tyD = pb.y - pa.y;
        var dLen = Math.hypot(txD, tyD) || 1;
        var perpX = -tyD / dLen;
        var perpY = txD / dLen;
        var wave =
          Math.sin(sv * Math.PI * 2.1 + time * 0.42 + spec.seed * 6.0) *
          Math.sin(sv * Math.PI) *
          waveAmp;
        var x = pt.x + perpX * wave;
        var y = pt.y + perpY * wave;
        var widthMod = 0.76 + 0.24 * Math.sin(sv * 7.5 + time * 0.38 + spec.seed * 5.0);
        var inletTaper = 1 - 0.64 * smoothstep(0.68, 1.0, sv);
        var tailFade = Math.sqrt(smoothstep(0, 0.03, sv - tailS));
        var headFade = Math.sqrt(smoothstep(0, 0.05, progress - sv));
        var hw = baseHalf * spec.width * widthMod * inletTaper * tailFade * headFade;
        pts.push({ x: x, y: y, px: perpX, py: perpY, half: hw });
      }
      // Soft overlapping bands: a dim translucent ribbon with no outline strokes.
      var layers = [
        [1.0, 64, 104, 190, 0.024],
        [0.82, 86, 126, 210, 0.026],
        [0.58, 112, 150, 228, 0.028],
        [0.32, 146, 182, 242, 0.026],
      ];
      for (var li = 0; li < layers.length; li += 1) {
        var L = layers[li];
        var la = L[4] * (0.85 + 0.15 * Math.sin(time * 0.7 + spec.seed * 6.28 + li * 0.6));
        ctx.fillStyle = "rgba(" + L[1] + "," + L[2] + "," + L[3] + "," + la + ")";
        ctx.beginPath();
        for (var a1 = 0; a1 < pts.length; a1 += 1) {
          var pa1 = pts[a1];
          var w = pa1.half * L[0];
          if (a1 === 0) ctx.moveTo(pa1.x + pa1.px * w, pa1.y + pa1.py * w);
          else ctx.lineTo(pa1.x + pa1.px * w, pa1.y + pa1.py * w);
        }
        for (var a2 = pts.length - 1; a2 >= 0; a2 -= 1) {
          var pb1 = pts[a2];
          var w2 = pb1.half * L[0];
          ctx.lineTo(pb1.x - pb1.px * w2, pb1.y - pb1.py * w2);
        }
        ctx.closePath();
        ctx.fill();
      }
      // One faint flowing glint inside the stream.
      ctx.strokeStyle = "rgba(226,240,255,0.11)";
      ctx.lineWidth = isMobile ? 1.0 : 1.2;
      ctx.setLineDash([logoSize * 0.05, logoSize * 0.12]);
      ctx.lineDashOffset = -(time * logoSize * 0.08 + spec.seed * 90);
      ctx.beginPath();
      for (var gi2 = 0; gi2 < pts.length; gi2 += 1) {
        var pg = pts[gi2];
        if (gi2 === 0) ctx.moveTo(pg.x, pg.y);
        else ctx.lineTo(pg.x, pg.y);
      }
      ctx.stroke();
      ctx.setLineDash([]);
    }
    ctx.lineCap = "butt";
  }

  function drawEndpointRipples(center, elapsed) {
    ctx.globalCompositeOperation = "lighter";
    for (var i = 0; i < streams.length; i += 1) {
      var et = elapsed - streams[i].finish;
      if (et <= 0 || et >= 0.75) continue;
      var off = endpointOffsets[i];
      var ex = center.x + off.x * logoSize;
      var ey = center.y + off.y * logoSize;
      var rad = (0.015 + et * 0.11) * logoSize;
      var a = (1 - smoothstep(0.15, 0.75, et)) * 0.07;
      ctx.strokeStyle = "rgba(120,158,230," + a + ")";
      ctx.lineWidth = Math.max(1, logoSize * 0.0045);
      ctx.beginPath();
      ctx.arc(ex, ey, rad, 0, TAU);
      ctx.stroke();
    }
  }

  function drawRipples(center, burstP) {
    if (burstP <= 0 || burstP >= 1) return;
    ctx.globalCompositeOperation = "lighter";
    for (var i = 0; i < 3; i += 1) {
      var rad = logoSize * (0.2 + burstP * 1.05 + i * 0.16);
      var a = ((1 - burstP) * 0.26) / (1 + i * 0.7);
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

    // Pointer magnet state
    if (activeReduced) {
      magnet.strength = 0;
    } else {
      if (pointer.inside && !magnet.init) {
        magnet.x = pointer.x / W;
        magnet.y = pointer.y / H;
        magnet.init = true;
      }
      if (pointer.inside) {
        var mEase = 1 - Math.exp(-dt * 16);
        magnet.x += (pointer.x / W - magnet.x) * mEase;
        magnet.y += (pointer.y / H - magnet.y) * mEase;
      }
      var sTarget = pointer.inside ? 1 : 0;
      magnet.strength += (sTarget - magnet.strength) * (1 - Math.exp(-dt * (sTarget > magnet.strength ? 6.5 : 2.8)));
    }
    var mRadius = isMobile ? 120 : 225;
    var absorbR = isMobile ? 7 : 11;

    // Ambient star-dust
    for (var ai = 0; ai < ambient.length; ai += 1) {
      var p = ambient[ai];
      if (!activeReduced) {
        if (p.dead) {
          p.respawn -= dt;
          if (p.respawn <= 0) spawnAmbient(p, true);
        } else {
          var wx =
            p.bvx +
            Math.sin(p.y * 10.5 + time * 0.7 * p.wander + p.phase) * 0.005 +
            Math.cos(p.x * 7.5 - time * 0.55 * p.wander + p.phase * 1.6) * 0.0026;
          var wy =
            p.bvy +
            Math.cos(p.x * 9.5 + time * 0.62 * p.wander + p.phase * 1.4) * 0.005 +
            Math.sin(p.y * 7.0 - time * 0.48 * p.wander + p.phase * 0.7) * 0.0026;
          var steer = Math.min(1, dt * 1.15);
          p.vx += (wx - p.vx) * steer;
          p.vy += (wy - p.vy) * steer;
          if (magnet.strength > 0.004 && magnet.init) {
            var ppx = p.x * W;
            var ppy = p.y * H;
            var dxm = ppx - magnet.x * W;
            var dym = ppy - magnet.y * H;
            var dist = Math.hypot(dxm, dym) || 1;
            if (dist < mRadius) {
              var f = 1 - dist / mRadius;
              var ux = dxm / dist;
              var uy = dym / dist;
              var pull = f * f * 1750 * magnet.strength;
              var swirl = f * (520 + 300 * p.swirl) * magnet.strength;
              var ax = -ux * pull - uy * swirl * p.swirlDir;
              var ay = -uy * pull + ux * swirl * p.swirlDir;
              p.vx += (ax / W) * dt;
              p.vy += (ay / H) * dt;
              var damp = Math.max(0, 1 - f * magnet.strength * dt * 2.0);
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
            var margin = 0.03;
            if (p.x < -margin) p.x = 1 + margin;
            else if (p.x > 1 + margin) p.x = -margin;
            if (p.y < -margin) p.y = 1 + margin;
            else if (p.y > 1 + margin) p.y = -margin;
            p.fadeIn = Math.min(1, p.fadeIn + dt * 1.7);
          }
        }
      }
      if (p.dead) continue;
      var tw = activeReduced ? 0.7 : 0.62 + 0.38 * Math.sin(time * p.twSpeed + p.phase);
      var pa = p.alpha * tw * (activeReduced ? 0.62 : p.fadeIn);
      if (pa <= 0.012) continue;
      ctx.globalAlpha = Math.min(1, pa);
      var dustSprite = p.color === 2 ? greenSprite : p.color === 1 ? paleSprite : blueSprite;
      ctx.drawImage(dustSprite, p.x * W - p.size / 2, p.y * H - p.size / 2, p.size, p.size);
    }
    ctx.globalAlpha = 1;

    // Water streams
    if (isGather) drawStreams(center, phaseTime);

    // Green converging particles
    if (!activeReduced && (isGather || isBurst)) {
      for (var gpi = 0; gpi < greenParticles.length; gpi += 1) {
        var gp = greenParticles[gpi];
        var local;
        if (isGather) {
          local = clamp01((phaseTime - 1.8 - gp.delay * 0.5) / 3.2);
        } else {
          local = clamp01(burstP + (gpi / greenParticles.length) * 0.25);
        }
        var e = 1 - Math.pow(1 - local, 2.2);
        var ang = gp.angle + e * gp.turns * TAU;
        var radius = logoSize * gp.radius * (1 - e);
        var px = center.x + Math.cos(ang) * radius;
        var py = center.y + Math.sin(ang) * radius;
        var ga = isGather
          ? smoothstep(0, 0.16, local) * (1 - smoothstep(0.82, 1, local)) * 0.78
          : (1 - e) * 0.5;
        if (ga > 0.008) {
          var gs = gp.size * (0.7 + 0.3 * (1 - e));
          ctx.globalAlpha = Math.min(1, ga);
          ctx.drawImage(greenSprite, px - gs / 2, py - gs / 2, gs, gs);
        }
      }
      ctx.globalAlpha = 1;
    }

    // Magnet trail motes
    if (!activeReduced && pointer.inside && magnet.strength > 0.25) {
      if (!emitInit) {
        emitInit = true;
        lastEmitX = pointer.x;
        lastEmitY = pointer.y;
      }
      var mdx = pointer.x - lastEmitX;
      var mdy = pointer.y - lastEmitY;
      var md = Math.hypot(mdx, mdy);
      var stepLen = isMobile ? 10 : 13;
      if (md > stepLen) {
        var moveAng = Math.atan2(mdy, mdx);
        var nEmit = Math.min(4, 1 + Math.floor(md / (stepLen * 1.6)));
        for (var k = 0; k < nEmit; k += 1) {
          var tr = trailParticles[trailCursor];
          trailCursor = (trailCursor + 1) % trailParticles.length;
          var ang = moveAng + Math.PI + (Math.random() - 0.5) * 2.6;
          var rad = (isMobile ? 22 : 30) + Math.random() * mRadius * 0.55;
          tr.active = true;
          tr.x = Math.min(0.98, Math.max(0.02, (pointer.x + Math.cos(ang) * rad) / W));
          tr.y = Math.min(0.98, Math.max(0.02, (pointer.y + Math.sin(ang) * rad) / H));
          var tang = 0.4 + Math.random() * 0.8;
          tr.vx = (Math.cos(ang) * 40 - Math.sin(ang) * tang * 60) / W;
          tr.vy = (Math.sin(ang) * 40 + Math.cos(ang) * tang * 60) / H;
          tr.maxLife = 1.1 + Math.random() * 0.9;
          tr.life = tr.maxLife;
          tr.age = 0;
          tr.size = isMobile ? 4.8 + Math.random() * 4.0 : 5.2 + Math.random() * 4.4;
          tr.alpha = 0.62 + Math.random() * 0.3;
          tr.color = Math.random() < 0.08 ? 2 : 1;
          tr.swirlDir = Math.random() < 0.5 ? 1 : -1;
        }
        lastEmitX = pointer.x;
        lastEmitY = pointer.y;
      }
    } else if (!pointer.inside) {
      emitInit = false;
    }
    if (!activeReduced) {
      for (var tri = 0; tri < trailParticles.length; tri += 1) {
        var tp = trailParticles[tri];
        if (!tp.active) continue;
        tp.age += dt;
        tp.life -= dt;
        var tpx = tp.x * W;
        var tpy = tp.y * H;
        var tdx = tpx - magnet.x * W;
        var tdy = tpy - magnet.y * H;
        var tdist = Math.hypot(tdx, tdy) || 1;
        var mstr = Math.max(magnet.strength, 0.25);
        if (tdist < mRadius * 1.45 && magnet.init) {
          var tf = Math.max(0, 1 - tdist / (mRadius * 1.45));
          var tux = tdx / tdist;
          var tuy = tdy / tdist;
          var tpull = (800 + tf * tf * 2400) * mstr;
          var tswirl = (380 + tf * 850) * mstr;
          var tax = -tux * tpull - tuy * tswirl * tp.swirlDir;
          var tay = -tuy * tpull + tux * tswirl * tp.swirlDir;
          tp.vx += (tax / W) * dt;
          tp.vy += (tay / H) * dt;
          var tdamp = Math.max(0, 1 - dt * 1.1);
          tp.vx *= tdamp;
          tp.vy *= tdamp;
        }
        tp.x += tp.vx * dt;
        tp.y += tp.vy * dt;
        if (tp.life <= 0 || tdist < absorbR + 2) {
          tp.active = false;
          continue;
        }
        var ageFade = smoothstep(0, 0.12, tp.age);
        var lifeFade = Math.pow(Math.max(0, tp.life / tp.maxLife), 0.7);
        var ta = tp.alpha * ageFade * lifeFade * (0.7 + 0.3 * magnet.strength);
        if (ta <= 0.008) continue;
        var ts = tp.size * (0.7 + 0.3 * lifeFade);
        ctx.globalAlpha = Math.min(1, ta);
        var trailSprite = tp.color === 2 ? greenSprite : paleSprite;
        ctx.drawImage(trailSprite, tp.x * W - ts / 2, tp.y * H - ts / 2, ts, ts);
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
    var logoAlpha = activeReduced ? 1 : isBurst ? 1 - smoothstep(0, 0.36, phaseTime) : 1;
    if (isGather) {
      drawLogoGather(center, logoAlpha, phaseTime);
    } else if (isHold) {
      drawLogoHold(center, logoAlpha, !activeReduced);
    }

    if (isGather) drawEndpointRipples(center, phaseTime);

    // Green bead
    var dotM = 0;
    if (activeReduced) dotM = 1;
    else if (isGather) dotM = smoothstep(0, 1, smoothstep(5.15, 5.8, phaseTime));
    else if (isHold) dotM = 1;
    else if (isBurst) dotM = smoothstep(0, 1, 1 - smoothstep(0, 0.26, phaseTime));
    var beadScale = logoSize * (1 + 0.0035 * Math.sin(time * 1.05) * (isHold ? 1 : 0));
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
