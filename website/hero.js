/* Snet hero — dependency-free port of the "convergence" hero effect
   (two cold beams converging to a breathing core + drifting particles,
   pointer parallax and a load-in sweep). No WebGL / no libraries. */
(function () {
  "use strict";
  var canvas = document.getElementById("hero-canvas");
  if (!canvas) return;
  var ctx = canvas.getContext("2d");
  if (!ctx) return;

  var host = canvas.closest(".hero") || canvas.parentElement;
  var reduce = false;
  try {
    reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  } catch (e) {}

  var dpr = Math.min(window.devicePixelRatio || 1, 2);
  var W = 0, H = 0, raf = 0, running = false, t0 = 0;
  var pointer = { x: 0.5, y: 0.5, tx: 0.5, ty: 0.5, inside: false };
  var core = { x: 0, y: 0, tx: 0, ty: 0 };
  var particles = [];
  var sprite = buildSprite();

  function buildSprite() {
    var s = 64, c = document.createElement("canvas");
    c.width = c.height = s;
    var g = c.getContext("2d");
    var grd = g.createRadialGradient(s / 2, s / 2, 0, s / 2, s / 2, s / 2);
    grd.addColorStop(0.0, "rgba(214,244,255,1)");
    grd.addColorStop(0.25, "rgba(120,210,255,0.72)");
    grd.addColorStop(0.6, "rgba(60,150,255,0.2)");
    grd.addColorStop(1.0, "rgba(40,120,220,0)");
    g.fillStyle = grd;
    g.fillRect(0, 0, s, s);
    return c;
  }

  function seed(p, init) {
    p.x = Math.random() * W;
    p.y = init ? Math.random() * H : H + Math.random() * 60;
    p.r = 0.8 + Math.random() * 1.9;
    p.a = 0.16 + Math.random() * 0.5;
    p.vx = (Math.random() - 0.5) * 0.12;
    p.vy = -(0.1 + Math.random() * 0.34);
    p.ph = Math.random() * Math.PI * 2;
    p.sp = 0.3 + Math.random() * 0.9;
    return p;
  }

  function resize() {
    var r = canvas.getBoundingClientRect();
    W = Math.max(1, Math.round(r.width));
    H = Math.max(1, Math.round(r.height));
    canvas.width = Math.round(W * dpr);
    canvas.height = Math.round(H * dpr);
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

    var target = reduce ? 44 : Math.round(Math.min(150, Math.max(46, (W * H) / 13000)));
    if (particles.length > target) particles.length = target;
    while (particles.length < target) particles.push(seed({}, true));

    core.x = core.tx = W * 0.64;
    core.y = core.ty = H * 0.44;
    if (reduce) draw(1200, 1);
  }

  function beam(x1, y1, cx, cy, time, phase, alpha) {
    var mx = (x1 + cx) / 2 + Math.sin(time * 0.8 + phase) * (W * 0.012);
    var my = (y1 + cy) / 2;
    ctx.beginPath();
    ctx.moveTo(x1, y1);
    ctx.quadraticCurveTo(mx, my, cx, cy);
    ctx.strokeStyle = "rgba(70,150,255," + (0.09 * alpha) + ")";
    ctx.lineWidth = 12;
    ctx.stroke();
    ctx.beginPath();
    ctx.moveTo(x1, y1);
    ctx.quadraticCurveTo(mx, my, cx, cy);
    ctx.strokeStyle = "rgba(156,218,255," + (0.46 * alpha) + ")";
    ctx.lineWidth = 1.3;
    ctx.stroke();
  }

  function tail(cx, cy, alpha) {
    var ex = cx + W * 0.16, ey = cy + H * 0.52;
    var mx = cx + W * 0.045, my = cy + H * 0.26;
    ctx.beginPath();
    ctx.moveTo(cx, cy);
    ctx.quadraticCurveTo(mx, my, ex, ey);
    ctx.strokeStyle = "rgba(90,170,255," + (0.08 * alpha) + ")";
    ctx.lineWidth = 9;
    ctx.stroke();
    ctx.beginPath();
    ctx.moveTo(cx, cy);
    ctx.quadraticCurveTo(mx, my, ex, ey);
    ctx.strokeStyle = "rgba(160,220,255," + (0.26 * alpha) + ")";
    ctx.lineWidth = 1.2;
    ctx.stroke();
  }

  function draw(time, reveal) {
    ctx.clearRect(0, 0, W, H);
    var cx = core.x, cy = core.y;
    var breathe = 0.82 + 0.18 * Math.sin(time * 0.0011);

    ctx.globalCompositeOperation = "lighter";

    beam(0, H * 1.02, cx, cy, time * 0.001, 0, reveal);
    beam(W, H * 1.02, cx, cy, time * 0.001, Math.PI, reveal);
    tail(cx, cy, reveal);

    var rad = Math.max(W, H) * (0.17 + 0.015 * Math.sin(time * 0.0011));
    var g = ctx.createRadialGradient(cx, cy, 0, cx, cy, rad);
    g.addColorStop(0, "rgba(120,205,255," + (0.4 * breathe * reveal) + ")");
    g.addColorStop(0.45, "rgba(60,150,255," + (0.13 * breathe * reveal) + ")");
    g.addColorStop(1, "rgba(30,90,200,0)");
    ctx.fillStyle = g;
    ctx.beginPath();
    ctx.arc(cx, cy, rad, 0, Math.PI * 2);
    ctx.fill();

    var cr = rad * 0.17;
    var cg = ctx.createRadialGradient(cx, cy, 0, cx, cy, cr);
    cg.addColorStop(0, "rgba(236,250,255," + (0.82 * breathe * reveal) + ")");
    cg.addColorStop(0.5, "rgba(150,220,255," + (0.38 * breathe * reveal) + ")");
    cg.addColorStop(1, "rgba(100,180,255,0)");
    ctx.fillStyle = cg;
    ctx.beginPath();
    ctx.arc(cx, cy, cr, 0, Math.PI * 2);
    ctx.fill();

    var half = Math.max(W, H) * 0.55;
    for (var i = 0; i < particles.length; i++) {
      var p = particles[i];
      var tw = 0.55 + 0.45 * Math.sin(time * 0.001 * p.sp + p.ph);
      var dx = p.x - cx, dy = p.y - cy;
      var dist = Math.sqrt(dx * dx + dy * dy);
      var near = Math.max(0, 1 - dist / half);
      var alpha = p.a * (0.32 + 0.68 * tw) * (0.45 + 0.55 * near) * reveal;
      if (alpha <= 0.012) continue;
      var size = p.r * 5;
      ctx.globalAlpha = Math.min(1, alpha);
      ctx.drawImage(sprite, p.x - size / 2, p.y - size / 2, size, size);
    }
    ctx.globalAlpha = 1;
    ctx.globalCompositeOperation = "source-over";
  }

  function step(now) {
    if (!running) return;
    raf = requestAnimationFrame(step);
    var el = now - t0;
    var reveal = Math.min(1, el / 1400);
    reveal = reveal * reveal * (3 - 2 * reveal);

    if (pointer.inside) {
      core.tx = W * 0.64 + (pointer.tx - 0.5) * W * 0.08;
      core.ty = H * 0.44 + (pointer.ty - 0.5) * H * 0.09;
    } else {
      core.tx = W * 0.64;
      core.ty = H * 0.44;
    }
    core.x += (core.tx - core.x) * 0.05;
    core.y += (core.ty - core.y) * 0.05;

    for (var i = 0; i < particles.length; i++) {
      var p = particles[i];
      p.x += p.vx + Math.sin(now * 0.0004 + p.ph) * 0.08;
      p.y += p.vy;
      if (p.y < -20) { seed(p, false); p.y = H + Math.random() * 40; }
      if (p.x < -20) p.x = W + 20;
      else if (p.x > W + 20) p.x = -20;
    }
    draw(now, reveal);
  }

  function start() {
    if (running || reduce) return;
    running = true;
    t0 = performance.now();
    raf = requestAnimationFrame(step);
  }
  function stop() {
    running = false;
    if (raf) cancelAnimationFrame(raf);
    raf = 0;
  }

  host.addEventListener("pointermove", function (e) {
    var r = canvas.getBoundingClientRect();
    pointer.tx = (e.clientX - r.left) / r.width;
    pointer.ty = (e.clientY - r.top) / r.height;
    pointer.inside = true;
  }, { passive: true });
  host.addEventListener("pointerleave", function () {
    pointer.inside = false;
  });

  var rt = 0;
  window.addEventListener("resize", function () {
    clearTimeout(rt);
    rt = setTimeout(resize, 120);
  }, { passive: true });

  if (!reduce && "IntersectionObserver" in window) {
    var vis = new IntersectionObserver(function (entries) {
      entries.forEach(function (en) {
        if (en.isIntersecting) start();
        else stop();
      });
    }, { threshold: 0.02 });
    vis.observe(canvas);
  }
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) stop();
    else start();
  });

  resize();
  if (!reduce) start();
})();
