/* Snet hero — dependency-free Canvas2D version of the logo convergence
   background: multiple light beams curve inward and assemble the white Snet
   glyph plus the green dot. Used by the offline standalone homepage. */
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

  var GATHER_SECONDS = 3.0;
  var HOLD_SECONDS = 3.4;
  var RELEASE_SECONDS = 1.15;
  var GAP_SECONDS = 1.85;
  var CLICK_RELEASE_SECONDS = 0.55;
  var CLICK_GAP_SECONDS = 1.05;

  var host = canvas.closest(".hero") || canvas.parentElement;
  var reduce = false;
  try {
    reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  } catch (e) {}

  var dpr = Math.min(window.devicePixelRatio || 1, 2);
  var W = 1;
  var H = 1;
  var logoSize = 240;
  var isMobile = window.innerWidth < 768;
  var raf = 0;
  var running = false;
  var time = 0;
  var last = 0;
  var inView = true;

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
      var points = [];
      var length = 0;
      try {
        length = el.getTotalLength();
      } catch (e) {
        length = 0;
      }
      if (length > 0) {
        for (var i = 0; i <= 48; i += 1) {
          var p = el.getPointAtLength((length * i) / 48);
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
    var SIZE = 512;
    var s = SIZE / 48;
    var paths = LOGO_PATHS.map(function (d) {
      var c = document.createElement("canvas");
      c.width = c.height = SIZE;
      var g = c.getContext("2d");
      var base = new Path2D(d);
      var transformed = false;
      var path = base;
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
      return c;
    });

    var dotCanvas = document.createElement("canvas");
    dotCanvas.width = dotCanvas.height = SIZE;
    var dg = dotCanvas.getContext("2d");
    var dx = LOGO_DOT.x * s;
    var dy = LOGO_DOT.y * s;
    var dr = LOGO_DOT.r * s;
    dg.shadowColor = "rgba(61,184,110,0.95)";
    dg.shadowBlur = 26;
    dg.fillStyle = "#3db86e";
    dg.beginPath();
    dg.arc(dx, dy, dr, 0, Math.PI * 2);
    dg.fill();
    dg.shadowBlur = 0;
    var grad = dg.createRadialGradient(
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
    return { paths: paths, dot: dotCanvas };
  }

  function buildBeamSpecs(sample) {
    var pointFor = function (pathIndex, at) {
      var arr = sample[pathIndex];
      return arr[Math.round(at * (arr.length - 1))];
    };
    var dot = {
      x: (LOGO_DOT.x - 24) / 48,
      y: (LOGO_DOT.y - 24) / 48,
    };
    var mainSpecs = isMobile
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
    var mainSources = isMobile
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
    var auxSpecs = isMobile
      ? [{ path: 1, at: 0.78 }]
      : [
          { path: 0, at: 0.16 },
          { path: 1, at: 0.86 },
          { path: 2, at: 0.84 },
        ];
    var auxSources = isMobile
      ? [[-0.06, 0.56]]
      : [
          [-0.06, 0.18],
          [1.08, 0.5],
          [0.1, 1.08],
        ];
    var bends = [0.11, -0.14, 0.1, -0.08, 0.13, -0.1, 0.09];
    var build = function (spec, source, index, alpha, aux) {
      var target = spec.dot ? dot : pointFor(spec.path, spec.at);
      return {
        tx: target.x,
        ty: target.y,
        sx: source[0],
        sy: source[1],
        alpha: alpha,
        bend: (aux ? 0.7 : 1) * bends[index % bends.length],
        seed: Math.random() * 10,
        delay: aux ? 0.12 + index * 0.03 : index * 0.035,
        aux: aux,
      };
    };
    return mainSpecs
      .map(function (s, i) {
        return build(s, mainSources[i], i, 1, false);
      })
      .concat(
        auxSpecs.map(function (s, i) {
          return build(s, auxSources[i], i + 2, 0.34, true);
        })
      );
  }

  var sample = sampleLogoPaths();
  var layers = createLogoLayers();
  layers.paths = layers.paths.concat([layers.dot]);
  var beams = buildBeamSpecs(sample);
  var logoStart = [0.24, 0.4, 0.56, 0.78];

  var pointer = {
    x: 0,
    y: 0,
    tx: 0,
    ty: 0,
    active: false,
    strength: 0,
    touchDown: false,
  };
  var cycle = { phase: "gather", elapsed: 0, gapSeconds: GAP_SECONDS };
  function enterPhase(phase, gapSeconds) {
    cycle.phase = phase;
    cycle.elapsed = 0;
    cycle.gapSeconds = gapSeconds == null ? GAP_SECONDS : gapSeconds;
  }
  function triggerReform() {
    if (reduce) return;
    if (cycle.phase === "gap") enterPhase("gather");
    else enterPhase("click");
  }
  function updateCycle(dt) {
    if (reduce) return;
    cycle.elapsed += dt;
    if (cycle.phase === "gather" && cycle.elapsed >= GATHER_SECONDS)
      enterPhase("hold");
    else if (cycle.phase === "hold" && cycle.elapsed >= HOLD_SECONDS)
      enterPhase("release");
    else if (cycle.phase === "release" && cycle.elapsed >= RELEASE_SECONDS)
      enterPhase("gap", GAP_SECONDS);
    else if (cycle.phase === "click" && cycle.elapsed >= CLICK_RELEASE_SECONDS)
      enterPhase("gap", CLICK_GAP_SECONDS);
    else if (cycle.phase === "gap" && cycle.elapsed >= cycle.gapSeconds)
      enterPhase("gather");
  }

  var sprite = (function () {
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
  })();

  var particles = [];
  function seedParticles() {
    var target = reduce ? 42 : isMobile ? 58 : 120;
    particles.length = 0;
    for (var i = 0; i < target; i += 1) {
      particles.push({
        x: Math.random(),
        y: Math.random(),
        vx: (Math.random() - 0.5) * 0.012,
        vy: (Math.random() - 0.5) * 0.008,
        size: 3.2 + Math.random() * 5.2,
        alpha: 0.18 + Math.random() * 0.34,
        phase: Math.random() * Math.PI * 2,
        speed: 0.4 + Math.random() * 1.0,
      });
    }
  }
  seedParticles();

  function getCenter() {
    var baseX = isMobile ? 0.5 : 0.6;
    var baseY = isMobile ? 0.38 : 0.45;
    return {
      x: W * baseX + (pointer.x - W * 0.5) * 0.022 * pointer.strength,
      y: H * baseY + (pointer.y - H * 0.5) * 0.018 * pointer.strength,
    };
  }

  function drawAura(center, alpha) {
    var rad = logoSize * 1.25;
    var g = ctx.createRadialGradient(
      center.x,
      center.y,
      0,
      center.x,
      center.y,
      rad
    );
    g.addColorStop(0, "rgba(59,123,255," + 0.14 * alpha + ")");
    g.addColorStop(0.45, "rgba(40,95,220," + 0.05 * alpha + ")");
    g.addColorStop(1, "rgba(20,50,140,0)");
    ctx.fillStyle = g;
    ctx.beginPath();
    ctx.arc(center.x, center.y, rad, 0, Math.PI * 2);
    ctx.fill();
  }

  function drawBeam(beam, center, progress, alpha, t) {
    if (alpha <= 0.003 || progress <= 0.002) return;
    var sx = beam.sx * W;
    var sy = beam.sy * H;
    var tx = center.x + beam.tx * logoSize;
    var ty = center.y + beam.ty * logoSize;
    var dx = tx - sx;
    var dy = ty - sy;
    var len = Math.hypot(dx, dy) || 1;
    var wobble = Math.sin(t * 0.55 + beam.seed) * 0.018;
    var bow = (beam.bend + wobble) * len;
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
    var steps = 30;
    var maxT = clamp01(progress);
    var pts = [];
    var lastT = 0;
    for (var i = 0; i <= steps; i += 1) {
      var ts = i / steps;
      if (ts > maxT) break;
      var mt = 1 - ts;
      pts.push({
        x:
          mt * mt * mt * p0x +
          3 * mt * mt * ts * p1x +
          3 * mt * ts * ts * p2x +
          ts * ts * ts * p3x,
        y:
          mt * mt * mt * p0y +
          3 * mt * mt * ts * p1y +
          3 * mt * ts * ts * p2y +
          ts * ts * ts * p3y,
      });
      lastT = ts;
    }
    if (lastT < maxT) {
      var ts2 = maxT;
      var mt2 = 1 - ts2;
      pts.push({
        x:
          mt2 * mt2 * mt2 * p0x +
          3 * mt2 * mt2 * ts2 * p1x +
          3 * mt2 * ts2 * ts2 * p2x +
          ts2 * ts2 * ts2 * p3x,
        y:
          mt2 * mt2 * mt2 * p0y +
          3 * mt2 * mt2 * ts2 * p1y +
          3 * mt2 * ts2 * ts2 * p2y +
          ts2 * ts2 * ts2 * p3y,
      });
    }
    if (pts.length < 2) return;
    ctx.beginPath();
    ctx.moveTo(pts[0].x, pts[0].y);
    for (var j = 1; j < pts.length; j += 1) ctx.lineTo(pts[j].x, pts[j].y);
    var grad = ctx.createLinearGradient(sx, sy, tx, ty);
    grad.addColorStop(0, "rgba(70,125,255," + 0.02 * alpha + ")");
    grad.addColorStop(0.45, "rgba(91,150,255," + 0.09 * alpha + ")");
    grad.addColorStop(1, "rgba(165,205,255," + 0.18 * alpha + ")");
    ctx.strokeStyle = grad;
    ctx.lineWidth = beam.aux ? 10 : 18;
    ctx.lineCap = "round";
    ctx.stroke();
    var grad2 = ctx.createLinearGradient(sx, sy, tx, ty);
    grad2.addColorStop(0, "rgba(80,135,255," + 0.03 * alpha + ")");
    grad2.addColorStop(0.45, "rgba(110,165,255," + 0.14 * alpha + ")");
    grad2.addColorStop(1, "rgba(185,220,255," + 0.28 * alpha + ")");
    ctx.strokeStyle = grad2;
    ctx.lineWidth = beam.aux ? 4 : 7;
    ctx.stroke();
    var grad3 = ctx.createLinearGradient(sx, sy, tx, ty);
    grad3.addColorStop(0, "rgba(120,170,255," + 0.08 * alpha + ")");
    grad3.addColorStop(0.45, "rgba(190,220,255," + 0.34 * alpha + ")");
    grad3.addColorStop(1, "rgba(230,242,255," + 0.62 * alpha + ")");
    ctx.strokeStyle = grad3;
    ctx.lineWidth = 1.15;
    ctx.stroke();

    var pulsePos = fract(t * 0.22 + beam.seed);
    var pulse2 = fract(pulsePos + 0.17);
    var draws = [pulsePos, pulse2];
    for (var k = 0; k < draws.length; k += 1) {
      var upt = draws[k];
      if (upt > maxT) continue;
      var m = 1 - upt;
      var px =
        m * m * m * p0x +
        3 * m * m * upt * p1x +
        3 * m * upt * upt * p2x +
        upt * upt * upt * p3x;
      var py =
        m * m * m * p0y +
        3 * m * m * upt * p1y +
        3 * m * upt * upt * p2y +
        upt * upt * upt * p3y;
      var pg = ctx.createRadialGradient(px, py, 0, px, py, 10);
      pg.addColorStop(0, "rgba(225,240,255," + 0.75 * alpha + ")");
      pg.addColorStop(0.3, "rgba(120,175,255," + 0.3 * alpha + ")");
      pg.addColorStop(1, "rgba(40,95,220,0)");
      ctx.fillStyle = pg;
      ctx.beginPath();
      ctx.arc(px, py, 10, 0, Math.PI * 2);
      ctx.fill();
    }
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
    logoSize = Math.max(
      146,
      Math.min(isMobile ? W * 0.62 : W * 0.255, H * 0.42, 360)
    );
    seedParticles();
    if (!pointer.active) {
      pointer.x = pointer.tx = W * 0.5;
      pointer.y = pointer.ty = H * 0.5;
    }
    if (reduce) drawStatic();
  }

  function draw(dt) {
    ctx.clearRect(0, 0, W, H);
    var activeReduced = reduce;
    if (!activeReduced) {
      time += dt;
      updateCycle(dt);
      pointer.x += (pointer.tx - pointer.x) * Math.min(1, dt * 10);
      pointer.y += (pointer.ty - pointer.y) * Math.min(1, dt * 10);
      if (pointer.active) pointer.strength = Math.min(1, pointer.strength + dt * 3);
      else pointer.strength = Math.max(0, pointer.strength - dt / 1.2);
    } else {
      pointer.strength = 0;
    }

    var center = getCenter();
    var phase = activeReduced ? "hold" : cycle.phase;
    var elapsed = cycle.elapsed;
    var gatherP = 1;
    var releaseP = 0;
    if (!activeReduced) {
      if (phase === "gather") gatherP = clamp01(elapsed / GATHER_SECONDS);
      else if (phase === "hold") gatherP = 1;
      else if (phase === "release" || phase === "click") {
        releaseP = clamp01(
          elapsed /
            (phase === "click" ? CLICK_RELEASE_SECONDS : RELEASE_SECONDS)
        );
      } else if (phase === "gap") {
        gatherP = 0;
        releaseP = 1;
      }
    }

    ctx.globalCompositeOperation = "lighter";

    var auraAlpha = activeReduced
      ? 0.75
      : phase === "hold"
      ? 1
      : phase === "gather"
      ? smoothstep(0.1, 0.9, gatherP)
      : 1 - releaseP;
    if (auraAlpha > 0.01) drawAura(center, auraAlpha);

    for (var i = 0; i < beams.length; i += 1) {
      var beam = beams[i];
      var progress = 0;
      var alpha = 0;
      if (activeReduced) {
        progress = 1;
        alpha = beam.aux ? 0.1 : 0.24;
      } else if (phase === "gather") {
        var p = clamp01((gatherP - beam.delay) / Math.max(0.1, 1 - beam.delay));
        progress = p * p * (3 - 2 * p);
        alpha = beam.alpha;
      } else if (phase === "hold") {
        progress = 1;
        alpha =
          beam.alpha * (0.46 + 0.06 * Math.sin(time * 1.6 + beam.seed * 0.2));
      } else if (phase === "release" || phase === "click") {
        progress = 1 - smoothstep(0, 0.9, releaseP);
        alpha = beam.alpha * (1 - smoothstep(0.1, 1, releaseP));
      }
      drawBeam(beam, center, progress, alpha, time);
    }

    for (var l = 0; l < layers.paths.length; l += 1) {
      var layerCanvas = layers.paths[l];
      var isDot = l === 3;
      var la = 0;
      if (activeReduced) la = 1;
      else if (phase === "gather") {
        la = smoothstep(logoStart[l], logoStart[l] + 0.2, gatherP);
        la *= smoothstep(0, 0.22, gatherP);
      } else if (phase === "hold") {
        la = 0.9 + 0.1 * Math.sin(time * 1.9 + (isDot ? 1 : 0));
      } else if (phase === "release" || phase === "click") {
        la = 1 - smoothstep(0, 0.95, releaseP);
      }
      if (isDot && (phase === "hold" || activeReduced)) {
        la *= 0.86 + 0.14 * (activeReduced ? 0.8 : Math.sin(time * 3.2) * 0.5 + 0.5);
      }
      if (la <= 0.004) continue;
      var scale =
        activeReduced
          ? 1
          : phase === "hold"
          ? 1 + 0.012 * Math.sin(time * 1.9)
          : phase === "gather"
          ? 0.96 + 0.04 * smoothstep(0.15, 0.95, gatherP)
          : 1 + 0.04 * releaseP;
      if (isDot && !activeReduced && phase === "hold") {
        scale *= 1 + 0.12 * Math.sin(time * 3.2);
      }
      var size = logoSize * scale;
      ctx.globalAlpha = clamp01(la);
      ctx.drawImage(
        layerCanvas,
        center.x - size / 2,
        center.y - size / 2,
        size,
        size
      );
    }
    ctx.globalAlpha = 1;

    for (var j = 0; j < particles.length; j += 1) {
      var pt = particles[j];
      if (!activeReduced) {
        pt.x += pt.vx * dt;
        pt.y += pt.vy * dt;
        if (pt.x < -0.02) pt.x = 1.02;
        else if (pt.x > 1.02) pt.x = -0.02;
        if (pt.y < -0.02) pt.y = 1.02;
        else if (pt.y > 1.02) pt.y = -0.02;
      }
      var tw = activeReduced
        ? 0.7
        : 0.55 + 0.45 * Math.sin(time * pt.speed + pt.phase);
      var pa = pt.alpha * tw * (activeReduced ? 0.65 : 1);
      if (pa <= 0.012) continue;
      ctx.globalAlpha = Math.min(1, pa);
      ctx.drawImage(
        sprite,
        pt.x * W - pt.size / 2,
        pt.y * H - pt.size / 2,
        pt.size,
        pt.size
      );
    }
    ctx.globalAlpha = 1;
    ctx.globalCompositeOperation = "source-over";
  }

  function drawStatic() {
    ctx.clearRect(0, 0, W, H);
    draw(0);
  }

  function step(now) {
    if (!running) return;
    raf = requestAnimationFrame(step);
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

  function setPointer(clientX, clientY) {
    var r = canvas.getBoundingClientRect();
    var x = clientX - r.left;
    var y = clientY - r.top;
    if (x < 0 || x > r.width || y < 0 || y > r.height) {
      pointer.active = false;
      return false;
    }
    pointer.tx = x;
    pointer.ty = y;
    pointer.active = true;
    return true;
  }
  window.addEventListener(
    "pointermove",
    function (e) {
      if (e.pointerType === "touch" && !pointer.touchDown) return;
      setPointer(e.clientX, e.clientY);
    },
    { passive: true }
  );
  window.addEventListener(
    "pointerdown",
    function (e) {
      if (e.pointerType === "mouse" && e.button !== 0) return;
      if (
        e.target &&
        e.target.closest &&
        e.target.closest("a, button, input, textarea, select, [role='button']")
      )
        return;
      if (!setPointer(e.clientX, e.clientY)) return;
      if (e.pointerType === "touch") pointer.touchDown = true;
      triggerReform();
    },
    { passive: true }
  );
  window.addEventListener(
    "pointerup",
    function (e) {
      if (e.pointerType === "touch") {
        pointer.touchDown = false;
        pointer.active = false;
      }
    },
    { passive: true }
  );
  window.addEventListener(
    "pointercancel",
    function (e) {
      if (e.pointerType === "touch") {
        pointer.touchDown = false;
        pointer.active = false;
      }
    },
    { passive: true }
  );
  window.addEventListener("blur", function () {
    pointer.active = false;
  });
  document.documentElement.addEventListener("mouseleave", function () {
    pointer.active = false;
  });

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
      if (reduce) {
        stop();
        drawStatic();
      } else {
        enterPhase("gather");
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
          if (inView) start();
          else stop();
        });
      },
      { threshold: 0.02 }
    );
    vis.observe(canvas);
  }
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) stop();
    else start();
  });
  if (
    host &&
    !reduce
  ) {
    /* keep pointer updates active across the hero background */
  }

  resize();
  if (reduce) drawStatic();
  else {
    draw(0);
    start();
  }
})();
