/* Snet hero — dependency-free Canvas2D implementation.
   Three light beams draw the exact Snet glyph (one ring + two semicircle
   strokes) by angular sweep; green particles converge into the dot.
   Clicking bursts the logo apart and restarts the convergence at the pointer. */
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

  var GATHER_SECONDS = 3.25;
  var BURST_SECONDS = 0.82;

  var LAYER_SPECS = [
    {
      start: -Math.PI / 2,
      span: 2.2,
      source: [0.27, -0.08],
      approach: 0.95,
      sweepDur: 1.35,
      seed: 0.17,
    },
    {
      start: Math.PI / 2,
      span: 2.16,
      source: [0.76, 1.08],
      approach: 1.05,
      sweepDur: 1.35,
      seed: 0.51,
    },
    {
      start: -Math.PI / 2,
      span: TAU,
      source: [0.84, -0.06],
      approach: 1.1,
      sweepDur: 1.7,
      seed: 0.83,
    },
  ];

  var host = canvas.closest(".hero") || canvas.parentElement;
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
  function fract(v) {
    return v - Math.floor(v);
  }

  function buildRadiusLookup(points, startAngle, span) {
    var bins = 64;
    var sum = new Float32Array(bins);
    var count = new Float32Array(bins);
    for (var i = 0; i < points.length; i += 1) {
      var p = points[i];
      var delta = Math.atan2(p.y, p.x) - startAngle;
      delta = ((delta % TAU) + TAU) % TAU;
      if (span < TAU - 0.05 && delta > span + 0.08) continue;
      var idx = Math.max(0, Math.min(bins - 1, Math.floor((delta / span) * (bins - 1))));
      sum[idx] += Math.hypot(p.x, p.y);
      count[idx] += 1;
    }
    var values = new Float32Array(bins);
    var last = -1;
    for (var j = 0; j < bins; j += 1) {
      if (count[j] > 0) {
        values[j] = sum[j] / count[j];
        last = j;
      } else {
        values[j] = last >= 0 ? values[last] : 0;
      }
    }
    var next = -1;
    for (var k = bins - 1; k >= 0; k -= 1) {
      if (count[k] > 0) next = values[k];
      else if (next >= 0) values[k] = values[k] > 0 ? (values[k] + next) * 0.5 : next;
    }
    return values;
  }
  function radiusAt(lookup, delta, span) {
    var bins = lookup.length;
    var pos = Math.max(0, Math.min(bins - 1, (delta / span) * (bins - 1)));
    var i0 = Math.floor(pos);
    var i1 = Math.min(bins - 1, i0 + 1);
    var f = pos - i0;
    return lookup[i0] * (1 - f) + lookup[i1] * f;
  }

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

  function createLogoLayers() {
    var SIZE = 512;
    var s = SIZE / 48;
    var paths = LOGO_PATHS.map(function (d) {
      var c = document.createElement("canvas");
      c.width = c.height = SIZE;
      var g = c.getContext("2d");
      var base = new Path2D(d);
      var path = base;
      var transformed = false;
      try {
        var matrix = new DOMMatrix([s, 0, 0, s, LOGO_TX * s, LOGO_TY * s]);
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
      return c;
    });
    var dot = document.createElement("canvas");
    dot.width = dot.height = SIZE;
    var dg = dot.getContext("2d");
    var dx = LOGO_DOT.x * s;
    var dy = LOGO_DOT.y * s;
    var dr = LOGO_DOT.r * s;
    dg.shadowColor = "rgba(61,184,110,0.95)";
    dg.shadowBlur = 24;
    dg.fillStyle = "#3db86e";
    dg.beginPath();
    dg.arc(dx, dy, dr, 0, TAU);
    dg.fill();
    dg.shadowBlur = 0;
    var grad = dg.createRadialGradient(dx - dr * 0.25, dy - dr * 0.25, dr * 0.1, dx, dy, dr * 1.15);
    grad.addColorStop(0, "#c6ffe0");
    grad.addColorStop(0.45, "#4dd88a");
    grad.addColorStop(1, "#239c5b");
    dg.fillStyle = grad;
    dg.beginPath();
    dg.arc(dx, dy, dr, 0, TAU);
    dg.fill();
    return { paths: paths, dot: dot };
  }

  function buildSprite() {
    var s = 64;
    var c = document.createElement("canvas");
    c.width = c.height = s;
    var g = c.getContext("2d");
    var grd = g.createRadialGradient(s / 2, s / 2, 0, s / 2, s / 2, s / 2);
    grd.addColorStop(0, "rgba(224,236,255,1)");
    grd.addColorStop(0.3, "rgba(91,150,255,0.65)");
    grd.addColorStop(0.65, "rgba(40,105,235,0.16)");
    grd.addColorStop(1, "rgba(20,60,170,0)");
    g.fillStyle = grd;
    g.fillRect(0, 0, s, s);
    return c;
  }
  function buildGreenSprite() {
    var s = 48;
    var c = document.createElement("canvas");
    c.width = c.height = s;
    var g = c.getContext("2d");
    var grd = g.createRadialGradient(s / 2, s / 2, 0, s / 2, s / 2, s / 2);
    grd.addColorStop(0, "rgba(214,255,231,1)");
    grd.addColorStop(0.28, "rgba(77,216,138,0.85)");
    grd.addColorStop(0.65, "rgba(35,156,91,0.22)");
    grd.addColorStop(1, "rgba(20,110,60,0)");
    g.fillStyle = grd;
    g.fillRect(0, 0, s, s);
    return c;
  }

  var sample = sampleLogoPaths();
  var layerLookups = LAYER_SPECS.map(function (spec, index) {
    return buildRadiusLookup(sample[index], spec.start, spec.span);
  });
  var layers = createLogoLayers();
  var sprite = buildSprite();
  var greenSprite = buildGreenSprite();

  var ambient = [];
  function seedAmbient() {
    var target = reduce ? 42 : isMobile ? 56 : 120;
    ambient.length = 0;
    for (var i = 0; i < target; i += 1) {
      ambient.push({
        x: Math.random(),
        y: Math.random(),
        vx: (Math.random() - 0.5) * 0.012,
        vy: (Math.random() - 0.5) * 0.008,
        size: 3.2 + Math.random() * 5.2,
        alpha: 0.16 + Math.random() * 0.3,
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
      size: 7 + Math.random() * 9,
    });
  }
  var burstParticles = [];
  for (var bi = 0; bi < (isMobile ? 110 : 220); bi += 1) {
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

  function getAnchor() {
    return {
      x: W * (isMobile ? 0.5 : 0.6),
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
        var r = logoSize * 0.03 + Math.random() * logoSize * 0.035;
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
      var speed = logoSize * (0.45 + Math.random() * 1.15);
      var swirl = (Math.random() - 0.5) * 0.35;
      p.x = x;
      p.y = y;
      p.vx = (dx / len) * speed + (-dy / len) * speed * swirl;
      p.vy = (dy / len) * speed + (dx / len) * speed * swirl;
      p.maxLife = 0.58 + Math.random() * 0.45;
      p.life = p.maxLife;
      p.size = 6 + Math.random() * 9;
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

  function drawBeam(spec, lookup, center, elapsed, t) {
    if (reduce || phase !== "gather" || elapsed <= 0.001) return;
    var alpha = 0;
    if (elapsed < spec.approach) {
      alpha = smoothstep(0, 0.12, clamp01(elapsed / spec.approach));
    } else {
      var end = spec.approach + spec.sweepDur;
      alpha = elapsed <= end ? 1 : 1 - smoothstep(0, 0.45, elapsed - end);
    }
    if (alpha <= 0.003) return;

    var sx = spec.source[0] * W;
    var sy = spec.source[1] * H;
    var r0 = radiusAt(lookup, 0, spec.span);
    var tx = center.x + Math.cos(spec.start) * r0 * logoSize;
    var ty = center.y + Math.sin(spec.start) * r0 * logoSize;
    var dx = tx - sx;
    var dy = ty - sy;
    var len = Math.hypot(dx, dy) || 1;
    var wobble = Math.sin(t * 0.55 + spec.seed) * 0.018;
    var bow = (0.08 + wobble) * len;
    var nx = -dy / len;
    var ny = dx / len;
    var p0x = sx;
    var p0y = sy;
    var p1x = sx + dx * 0.32 + nx * bow;
    var p1y = sy + dy * 0.32 + ny * bow;
    var p2x = sx + dx * 0.68 + nx * bow * 0.62;
    var p2y = sy + dy * 0.68 + ny * bow * 0.62;
    var p3x = tx;
    var p3y = ty;

    var ap = smoothstep(0, 1, clamp01(elapsed / spec.approach));
    var pts = [];
    var approachCount = Math.max(1, Math.ceil(24 * Math.max(0.02, ap)));
    for (var i = 0; i <= approachCount; i += 1) {
      var ts = (ap * i) / approachCount;
      var mt = 1 - ts;
      pts.push({
        x: mt * mt * mt * p0x + 3 * mt * mt * ts * p1x + 3 * mt * ts * ts * p2x + ts * ts * ts * p3x,
        y: mt * mt * mt * p0y + 3 * mt * mt * ts * p1y + 3 * mt * ts * ts * p2y + ts * ts * ts * p3y,
      });
    }
    if (elapsed >= spec.approach) {
      var sweepE = smoothstep(0, 1, clamp01((elapsed - spec.approach) / spec.sweepDur));
      if (sweepE > 0.0005) {
        var totalDelta = spec.span * sweepE;
        var arcCount = Math.max(1, Math.ceil(32 * sweepE));
        for (var k = 1; k <= arcCount; k += 1) {
          var delta = (totalDelta * k) / arcCount;
          var rr = radiusAt(lookup, delta, spec.span);
          var ang = spec.start + delta;
          pts.push({
            x: center.x + Math.cos(ang) * rr * logoSize,
            y: center.y + Math.sin(ang) * rr * logoSize,
          });
        }
      }
    }
    if (pts.length < 2) return;
    var first = pts[0];
    var head = pts[pts.length - 1];
    ctx.beginPath();
    ctx.moveTo(pts[0].x, pts[0].y);
    for (var j = 1; j < pts.length; j += 1) ctx.lineTo(pts[j].x, pts[j].y);
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    var grad = ctx.createLinearGradient(first.x, first.y, head.x, head.y);
    grad.addColorStop(0, "rgba(70,125,255," + 0.02 * alpha + ")");
    grad.addColorStop(0.45, "rgba(91,150,255," + 0.09 * alpha + ")");
    grad.addColorStop(1, "rgba(165,205,255," + 0.18 * alpha + ")");
    ctx.strokeStyle = grad;
    ctx.lineWidth = 18;
    ctx.stroke();
    var grad2 = ctx.createLinearGradient(first.x, first.y, head.x, head.y);
    grad2.addColorStop(0, "rgba(80,135,255," + 0.03 * alpha + ")");
    grad2.addColorStop(0.45, "rgba(110,165,255," + 0.14 * alpha + ")");
    grad2.addColorStop(1, "rgba(185,220,255," + 0.28 * alpha + ")");
    ctx.strokeStyle = grad2;
    ctx.lineWidth = 7;
    ctx.stroke();
    var grad3 = ctx.createLinearGradient(first.x, first.y, head.x, head.y);
    grad3.addColorStop(0, "rgba(120,170,255," + 0.08 * alpha + ")");
    grad3.addColorStop(0.45, "rgba(190,220,255," + 0.34 * alpha + ")");
    grad3.addColorStop(1, "rgba(230,242,255," + 0.62 * alpha + ")");
    ctx.strokeStyle = grad3;
    ctx.lineWidth = 1.15;
    ctx.stroke();

    var pulse = fract(t * 0.24 + spec.seed);
    var pi = Math.min(pts.length - 1, Math.round(pulse * (pts.length - 1)));
    var pp = pts[pi];
    var pg = ctx.createRadialGradient(pp.x, pp.y, 0, pp.x, pp.y, 9);
    pg.addColorStop(0, "rgba(225,240,255," + 0.7 * alpha + ")");
    pg.addColorStop(0.3, "rgba(120,175,255," + 0.28 * alpha + ")");
    pg.addColorStop(1, "rgba(40,95,220,0)");
    ctx.fillStyle = pg;
    ctx.beginPath();
    ctx.arc(pp.x, pp.y, 9, 0, TAU);
    ctx.fill();

    var hg = ctx.createRadialGradient(head.x, head.y, 0, head.x, head.y, 16);
    hg.addColorStop(0, "rgba(240,247,255," + 0.88 * alpha + ")");
    hg.addColorStop(0.25, "rgba(160,205,255," + 0.5 * alpha + ")");
    hg.addColorStop(0.6, "rgba(70,130,255," + 0.16 * alpha + ")");
    hg.addColorStop(1, "rgba(40,95,220,0)");
    ctx.fillStyle = hg;
    ctx.beginPath();
    ctx.arc(head.x, head.y, 16, 0, TAU);
    ctx.fill();
  }

  function drawLayerClipped(layerCanvas, center, size, spec, sweep, alpha) {
    if (alpha <= 0.003 || sweep <= 0.001) return;
    ctx.save();
    var full = sweep >= spec.span - 0.012;
    if (!full) {
      ctx.beginPath();
      ctx.moveTo(center.x, center.y);
      ctx.arc(center.x, center.y, size * 0.78, spec.start, spec.start + sweep, false);
      ctx.closePath();
      ctx.clip();
    }
    ctx.globalAlpha = alpha;
    ctx.drawImage(layerCanvas, center.x - size / 2, center.y - size / 2, size, size);
    ctx.restore();
  }

  function resize() {
    var r = canvas.getBoundingClientRect();
    W = Math.max(1, Math.round(r.width));
    H = Math.max(1, Math.round(r.height));
    isMobile = window.innerWidth < 768;
    dpr = Math.min(window.devicePixelRatio || 1, isMobile ? 1.5 : 2);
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
      var ease = 1 - Math.exp(-dt * 9);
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
    var isBurst = !activeReduced && phase === "burst";
    var burstP = isBurst ? clamp01(phaseTime / BURST_SECONDS) : 0;
    var logoOpacity = activeReduced ? 1 : isBurst ? 1 - smoothstep(0, 0.16, phaseTime) : 1;
    var breath = activeReduced ? 1 : phase === "hold" ? 1 + 0.07 * Math.sin(time * 1.7) : 1;

    ctx.globalCompositeOperation = "lighter";

    // Aura
    var auraAlpha = activeReduced
      ? 0.75
      : phase === "hold"
      ? 1
      : phase === "gather"
      ? smoothstep(0.1, 2.0, phaseTime)
      : 1 - burstP;
    if (auraAlpha > 0.01) {
      var rad = logoSize * 1.25;
      var ag = ctx.createRadialGradient(center.x, center.y, 0, center.x, center.y, rad);
      ag.addColorStop(0, "rgba(59,123,255," + 0.14 * auraAlpha + ")");
      ag.addColorStop(0.45, "rgba(40,95,220," + 0.05 * auraAlpha + ")");
      ag.addColorStop(1, "rgba(20,50,140,0)");
      ctx.fillStyle = ag;
      ctx.beginPath();
      ctx.arc(center.x, center.y, rad, 0, TAU);
      ctx.fill();
    }

    // Beams: approach then continue along the glyph contour as the carving head
    if (!activeReduced && phase === "gather") {
      for (var i = 0; i < LAYER_SPECS.length; i += 1) {
        drawBeam(LAYER_SPECS[i], layerLookups[i], center, phaseTime, time);
      }
    }

    // Logo path strokes via angular sweep
    for (var l = 0; l < LAYER_SPECS.length; l += 1) {
      var s = LAYER_SPECS[l];
      var sweep = 0;
      if (activeReduced) sweep = s.span;
      else if (phase === "gather") {
        var t = clamp01((phaseTime - s.approach) / s.sweepDur);
        sweep = smoothstep(0, 1, t) * s.span;
      } else sweep = s.span;
      var size = logoSize * (activeReduced ? 1 : phase === "hold" ? 1 + 0.008 * Math.sin(time * 1.7) : 1);
      drawLayerClipped(layers.paths[l], center, size, s, sweep, logoOpacity * breath);
    }

    // Green dot layer
    var dotOpacity = 0;
    if (activeReduced) dotOpacity = 1;
    else if (phase === "gather") dotOpacity = smoothstep(2.45, 2.85, phaseTime);
    else if (phase === "hold") dotOpacity = 1;
    else if (phase === "burst") dotOpacity = 1 - smoothstep(0, 0.12, phaseTime);
    if (dotOpacity > 0.003) {
      var dotScale = logoSize * (1 + (phase === "hold" && !activeReduced ? 0.09 * Math.sin(time * 2.8) : 0));
      ctx.globalAlpha = clamp01(dotOpacity * (activeReduced ? 0.95 : 0.9 + 0.1 * Math.sin(time * 2.8)));
      ctx.drawImage(layers.dot, center.x - dotScale / 2, center.y - dotScale / 2, dotScale, dotScale);
      ctx.globalAlpha = 1;
    }

    // Green converging particles
    if (!activeReduced && (phase === "gather" || phase === "burst")) {
      for (var g = 0; g < greenParticles.length; g += 1) {
        var gp = greenParticles[g];
        var local;
        if (phase === "gather") {
          var span = 1.7;
          local = clamp01((phaseTime - 0.9 - gp.delay * 0.4) / span);
        } else {
          local = clamp01(burstP + (g / greenParticles.length) * 0.25);
        }
        var e = 1 - Math.pow(1 - local, 2.2);
        var ang = gp.angle + e * gp.turns * TAU;
        var radius = logoSize * gp.radius * (1 - e);
        var px = center.x + Math.cos(ang) * radius;
        var py = center.y + Math.sin(ang) * radius;
        var ga =
          phase === "gather"
            ? smoothstep(0, 0.16, local) * (1 - smoothstep(0.82, 1, local)) * 0.9
            : (1 - e) * 0.6;
        if (ga > 0.008) {
          var gs = gp.size * (0.7 + 0.3 * (1 - e));
          ctx.globalAlpha = Math.min(1, ga);
          ctx.drawImage(greenSprite, px - gs / 2, py - gs / 2, gs, gs);
        }
      }
      ctx.globalAlpha = 1;
    }

    // Burst particles
    for (var b = 0; b < burstParticles.length; b += 1) {
      var bp = burstParticles[b];
      if (bp.life <= 0) continue;
      bp.life -= dt;
      var f = Math.max(0, bp.life / bp.maxLife);
      if (f <= 0) continue;
      bp.x += bp.vx * dt;
      bp.y += bp.vy * dt;
      bp.vx *= 0.985;
      bp.vy *= 0.985;
      var bs = bp.size * (0.7 + 0.5 * f);
      ctx.globalAlpha = Math.min(1, Math.pow(f, 1.35));
      ctx.drawImage(bp.green ? greenSprite : sprite, bp.x - bs / 2, bp.y - bs / 2, bs, bs);
    }
    ctx.globalAlpha = 1;

    // Ambient particles
    for (var a = 0; a < ambient.length; a += 1) {
      var p = ambient[a];
      if (!activeReduced) {
        p.x += p.vx * dt;
        p.y += p.vy * dt;
        if (p.x < -0.02) p.x = 1.02;
        else if (p.x > 1.02) p.x = -0.02;
        if (p.y < -0.02) p.y = 1.02;
        else if (p.y > 1.02) p.y = -0.02;
      }
      var tw = activeReduced ? 0.7 : 0.55 + 0.45 * Math.sin(time * p.speed + p.phase);
      var pa = p.alpha * tw * (activeReduced ? 0.65 : 1);
      if (pa <= 0.012) continue;
      ctx.globalAlpha = Math.min(1, pa);
      ctx.drawImage(sprite, p.x * W - p.size / 2, p.y * H - p.size / 2, p.size, p.size);
    }
    ctx.globalAlpha = 1;
    ctx.globalCompositeOperation = "source-over";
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
