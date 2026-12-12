import * as THREE from "./vendor/three/three.module.js";

/* Exploded 3D view of the Snet client:
   - a WINDOW layer (full window size, rounded frosted glass) at the back,
     carrying the title bar / tabs at its top;
   - the content sections (Public access, Subnet routes, Members) float in
     front of it at increasing Z, so the whole product reads as one window
     disassembled into layers (iOS liquid-glass look). */

const C = {
  text: "#eaf1ff", muted: "#9db0d2", faint: "#6b7e9e", ok: "#34d399",
  warn: "#fbbf24", blue: "#5cc8ff", danger: "#f87171", link: "#bfe4ff",
};
const FONT = "-apple-system, 'SF Pro Display', 'PingFang SC', 'Microsoft YaHei', sans-serif";
const MONO = "ui-monospace, 'SF Mono', Menlo, Consolas, monospace";

function rr(ctx, x, y, w, h, r) {
  r = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + r, y);
  ctx.arcTo(x + w, y, x + w, y + h, r);
  ctx.arcTo(x + w, y + h, x, y + h, r);
  ctx.arcTo(x, y + h, x, y, r);
  ctx.arcTo(x, y, x + w, y, r);
  ctx.closePath();
}
function T(ctx, s, x, y, size, weight, color, align) {
  ctx.fillStyle = color;
  ctx.font = weight + " " + size + "px " + FONT;
  ctx.textAlign = align || "left"; ctx.textBaseline = "alphabetic";
  ctx.fillText(s, x, y);
}
function Tm(ctx, s, x, y, size, weight, color, align) {
  ctx.fillStyle = color;
  ctx.font = weight + " " + size + "px " + MONO;
  ctx.textAlign = align || "left"; ctx.textBaseline = "alphabetic";
  ctx.fillText(s, x, y);
}
function pill(ctx, x, y, w, h, label, color, bg, size) {
  rr(ctx, x, y, w, h, h / 2); ctx.fillStyle = bg; ctx.fill();
  ctx.fillStyle = color; ctx.font = "600 " + (size || 16) + "px " + FONT;
  ctx.textAlign = "center"; ctx.textBaseline = "middle";
  ctx.fillText(label, x + w / 2, y + h / 2 + 1); ctx.textBaseline = "alphabetic";
}
function toggle(ctx, x, y, on, color) {
  const w = 46, h = 24;
  rr(ctx, x, y, w, h, h / 2);
  ctx.fillStyle = on ? color : "rgba(255,255,255,0.16)"; ctx.fill();
  ctx.beginPath(); ctx.arc(on ? x + w - h / 2 : x + h / 2, y + h / 2, 9, 0, Math.PI * 2);
  ctx.fillStyle = "#fff"; ctx.fill();
}
function dot(ctx, x, y, color) {
  ctx.beginPath(); ctx.arc(x, y, 5, 0, Math.PI * 2); ctx.fillStyle = color; ctx.fill();
}
function arrow(ctx, x, y, color) {
  ctx.strokeStyle = color; ctx.lineWidth = 2.2; ctx.beginPath();
  ctx.moveTo(x, y); ctx.lineTo(x + 22, y);
  ctx.moveTo(x + 16, y - 6); ctx.lineTo(x + 22, y); ctx.lineTo(x + 16, y + 6); ctx.stroke();
}
function cross(ctx, x, y, color) {
  ctx.strokeStyle = color; ctx.lineWidth = 2.2; ctx.beginPath();
  ctx.moveTo(x - 6, y - 6); ctx.lineTo(x + 6, y + 6);
  ctx.moveTo(x + 6, y - 6); ctx.lineTo(x - 6, y + 6); ctx.stroke();
}
function chev(ctx, x, y, color) {
  ctx.strokeStyle = color; ctx.lineWidth = 2; ctx.beginPath();
  ctx.moveTo(x, y - 7); ctx.lineTo(x + 7, y); ctx.lineTo(x, y + 7); ctx.stroke();
}

/* -------- slices (match the attached client screenshot) -------- */
function drawTop(ctx) {
  // app bar (x40..110 reserved for the 3D logo)
  T(ctx, "Snet", 118, 62, 30, "800", C.text);
  T(ctx, "Your private network", 118, 92, 16, "500", C.muted);
  pill(ctx, 320, 44, 82, 26, "v1.4.3", C.muted, "rgba(255,255,255,0.08)", 15);
  dot(ctx, 754, 54, C.ok); T(ctx, "snetd", 770, 60, 16, "600", C.muted);
  // tabs
  rr(ctx, 40, 104, 156, 44, 12); ctx.fillStyle = "rgba(255,255,255,0.12)"; ctx.fill();
  dot(ctx, 62, 126, C.ok); T(ctx, "HomeNET", 78, 133, 19, "700", C.text);
  rr(ctx, 206, 104, 44, 44, 12); ctx.fillStyle = "rgba(255,255,255,0.06)"; ctx.fill();
  T(ctx, "+", 228, 135, 26, "500", C.muted, "center");
  // banner (full width)
  rr(ctx, 40, 166, 920, 46, 12); ctx.fillStyle = "rgba(80,150,230,0.16)"; ctx.fill();
  T(ctx, "New version available", 500, 195, 17, "600", C.link, "center");
  // net header
  T(ctx, "HomeNET", 40, 262, 36, "800", C.text);
  pill(ctx, 210, 236, 64, 30, "Svp", C.muted, "rgba(255,255,255,0.08)", 15);
  pill(ctx, 284, 236, 300, 30, "snet.uizhi.eu.org:8090", C.blue, "rgba(92,200,255,0.14)", 15);
  pill(ctx, 786, 238, 110, 28, "\u22ee  More", C.muted, "rgba(255,255,255,0.08)", 15);
  toggle(ctx, 914, 240, true, C.ok);
  Tm(ctx, "ARP38YT   \u00b7   \u2191 1.3 KB/s   \u00b7   \u2193 457 B/s   \u00b7   NAT cone", 40, 306, 16, "500", C.faint);
}

function drawPub(ctx) {
  const L = 40, R = 960;
  T(ctx, "Public access", L, 46, 22, "800", C.text);
  pill(ctx, 200, 24, 76, 26, "1 route", C.warn, "rgba(251,191,36,0.16)", 13);
  T(ctx, "Allow public access", R - 58, 46, 15, "600", C.muted, "right");
  toggle(ctx, 914, 28, true, C.ok);
  dot(ctx, 46, 92, C.warn);
  T(ctx, "This device allows public access. The network owner can expose local ports to the internet.", 64, 98, 13, "500", "rgba(251,220,150,0.92)");
  T(ctx, "Make sure the exposed service is secure, and turn off \u201cAllow public access\u201d when it is no longer needed.", 64, 117, 13, "500", "rgba(251,220,150,0.72)");
  dot(ctx, 46, 150, C.ok);
  T(ctx, "sdriver:8095", 64, 156, 16, "700", C.text);
  arrow(ctx, 432, 152, C.muted);
  Tm(ctx, "https://snet-admin.shidi.eu\u2026", R, 156, 15, "500", C.link, "right");
}

function drawRoute(ctx) {
  const L = 40, R = 960;
  T(ctx, "Subnet routes", L, 46, 22, "800", C.text);
  T(ctx, "Routes published", 200, 46, 13, "600", C.faint);
  const rows = [["S.shidi-NAS", "10.7.86.0/24", true], ["sdriver", "192.168.1.0/24", true], ["Relay HUB", "20.247.166.64/32", true]];
  rows.forEach((r, i) => {
    const y = 96 + i * 44;
    dot(ctx, 46, y - 6, C.ok); T(ctx, r[0], 64, y, 17, "700", C.text);
    arrow(ctx, 432, y - 6, C.faint);
    Tm(ctx, r[1], 890, y, 15, "500", C.text, "right");
    toggle(ctx, 914, y - 18, r[2], C.ok);
  });
}

function drawMembers(ctx) {
  const L = 40, R = 960;
  T(ctx, "Members", L, 46, 22, "800", C.text);
  T(ctx, "5 members", 132, 46, 13, "600", C.faint);
  const rows = [
    ["sdserver", "10.88.0.44", "how", true],
    ["S.shidi-NAS", "10.88.0.111", "arrow", true],
    ["Shidi-PC", "10.88.0.6", "arrow", true],
    ["ShidiP", "10.88.0.2", "cross", false],
    ["S.shidi-MacBook", "10.88.0.1", "cross", false],
  ];
  rows.forEach((r, i) => {
    const y = 98 + i * 38;
    dot(ctx, 46, y - 6, r[3] ? C.ok : C.faint);
    if (r[0] === "Shidi-PC") T(ctx, "\u265b", 62, y, 14, "600", C.warn);
    T(ctx, r[0], 80, y, 16, "700", r[3] ? C.text : C.muted);
    if (r[2] === "how") pill(ctx, 190, y - 18, 108, 24, "This device", C.blue, "rgba(92,200,255,0.16)", 12);
    else if (r[2] === "arrow") arrow(ctx, 360, y - 6, C.faint);
    else cross(ctx, 388, y - 6, C.faint);
    Tm(ctx, r[1], 900, y, 15, "500", r[3] ? C.text : C.muted, "right");
    chev(ctx, 946, y - 6, C.faint);
  });
}

const TEX_W = 1000;
const WORLD_W = 7.4;
const PX = WORLD_W / TEX_W;           // world units per canvas pixel
const DEPTH = 0.15;
const HEADER_H = 330;                 // title bar + tabs + banner + net header
const PUB_H = 210, ROUTE_H = 220, MEM_H = 300;
const GAP_PX = 68, PAD_TOP = 40, PAD_BOTTOM = 54;

const CONTENT = [
  { id: "pub", h: PUB_H, color: 0x4a3a16, draw: drawPub, z: 1.8, topPx: HEADER_H + PAD_TOP },
  { id: "route", h: ROUTE_H, color: 0x123a4a, draw: drawRoute, z: 2.0, topPx: HEADER_H + PAD_TOP + PUB_H + GAP_PX },
  { id: "members", h: MEM_H, color: 0x212f49, draw: drawMembers, z: 1.2, topPx: HEADER_H + PAD_TOP + PUB_H + GAP_PX + ROUTE_H + GAP_PX },
];
const WIN_H = HEADER_H + PAD_TOP + PUB_H + GAP_PX + ROUTE_H + GAP_PX + MEM_H + PAD_BOTTOM;

/* -------- factories -------- */
function makeTex(canvas, renderer) {
  const tex = new THREE.CanvasTexture(canvas);
  tex.colorSpace = THREE.SRGBColorSpace;
  tex.anisotropy = renderer ? renderer.capabilities.getMaxAnisotropy() : 4;
  return tex;
}
function makeEnvTexture(renderer) {
  const c = document.createElement("canvas");
  c.width = 512; c.height = 256;
  const g = c.getContext("2d");
  const grd = g.createLinearGradient(0, 0, 0, 256);
  grd.addColorStop(0, "#0c1730"); grd.addColorStop(0.5, "#1d3f60");
  grd.addColorStop(0.72, "#5a97b8"); grd.addColorStop(1, "#0c1730");
  g.fillStyle = grd; g.fillRect(0, 0, 512, 256);
  [[392, 78, 72, "rgba(185,235,255,0.95)"], [120, 70, 80, "rgba(90,160,235,0.6)"], [300, 210, 90, "rgba(40,100,150,0.55)"]]
    .forEach(function (b) {
      const rg = g.createRadialGradient(b[0], b[1], 0, b[0], b[1], b[2]);
      rg.addColorStop(0, b[3]); rg.addColorStop(1, "rgba(0,0,0,0)");
      g.fillStyle = rg; g.beginPath(); g.arc(b[0], b[1], b[2], 0, Math.PI * 2); g.fill();
    });
  const tex = new THREE.CanvasTexture(c);
  tex.mapping = THREE.EquirectangularReflectionMapping;
  tex.colorSpace = THREE.SRGBColorSpace;
  const pmrem = new THREE.PMREMGenerator(renderer);
  const env = pmrem.fromEquirectangular(tex).texture;
  tex.dispose(); pmrem.dispose();
  return env;
}
function makeNoiseTexture() {
  const s = 256, c = document.createElement("canvas"); c.width = c.height = s;
  const g = c.getContext("2d"); const img = g.createImageData(s, s);
  for (let i = 0; i < s * s; i++) {
    const v = 150 + Math.random() * 105;
    img.data[i * 4] = v; img.data[i * 4 + 1] = v; img.data[i * 4 + 2] = v; img.data[i * 4 + 3] = 255;
  }
  g.putImageData(img, 0, 0);
  const tex = new THREE.CanvasTexture(c);
  tex.wrapS = tex.wrapT = THREE.RepeatWrapping; tex.repeat.set(3, 3);
  return tex;
}
function roundedPlate(w, h, depth, r) {
  const s = new THREE.Shape();
  const x = -w / 2, y = -h / 2;
  s.moveTo(x + r, y);
  s.lineTo(x + w - r, y); s.quadraticCurveTo(x + w, y, x + w, y + r);
  s.lineTo(x + w, y + h - r); s.quadraticCurveTo(x + w, y + h, x + w - r, y + h);
  s.lineTo(x + r, y + h); s.quadraticCurveTo(x, y + h, x, y + h - r);
  s.lineTo(x, y + r); s.quadraticCurveTo(x, y, x + r, y);
  const geo = new THREE.ExtrudeGeometry(s, {
    depth: depth, bevelEnabled: true, bevelThickness: 0.03, bevelSize: 0.03, bevelSegments: 2, curveSegments: 16,
  });
  geo.center();
  return geo;
}

function boot(logoImg) {
  const canvas = document.getElementById("console3d");
  if (!canvas) return;
  let renderer;
  try {
    renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: true, powerPreference: "high-performance" });
  } catch (e) {
    var img = document.createElement("img");
    img.className = "console3d"; img.alt = ""; img.src = "assets/console3d-preview.png";
    canvas.style.display = "none";
    if (canvas.parentElement) canvas.parentElement.appendChild(img);
    return;
  }
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.outputColorSpace = THREE.SRGBColorSpace;

  const scene = new THREE.Scene();
  const noiseTex = makeNoiseTexture();
  scene.environment = makeEnvTexture(renderer);
  const group = new THREE.Group();
  scene.add(group);
  const coreObjs = [];

  function glass(color, opacity) {
    return new THREE.MeshPhysicalMaterial({
      color: color, metalness: 0.0, roughness: 0.62, roughnessMap: noiseTex,
      clearcoat: 0.9, clearcoatRoughness: 0.35, transparent: true, opacity: opacity,
      envMapIntensity: 1.4, sheen: 1, sheenRoughness: 0.7, sheenColor: new THREE.Color(0xbfe6ff),
      side: THREE.FrontSide,
    });
  }
  function plateMesh(w, h, color, opacity) {
    return new THREE.Mesh(roundedPlate(w, h, DEPTH, 0.16), glass(color, opacity));
  }
  function faceMesh(w, h, tex) {
    const m = new THREE.MeshBasicMaterial({ map: tex, transparent: true, depthWrite: false });
    const f = new THREE.Mesh(new THREE.PlaneGeometry(w * 0.99, h * 0.99), m);
    f.position.z = DEPTH / 2 + 0.12;
    return f;
  }

  // ---- WINDOW layer: full-window-size glass with the title bar at the top ----
  const winCanvas = document.createElement("canvas");
  winCanvas.width = TEX_W; winCanvas.height = WIN_H;
  drawTop(winCanvas.getContext("2d"));
  const winW = WORLD_W;
  const winH = WIN_H * PX;
  const winDepth = DEPTH;
  const winGroup = new THREE.Group();
  winGroup.add(new THREE.Mesh(roundedPlate(winW, winH, winDepth, 0.16), glass(0x1b2842, 0.34)));
  const winFace = new THREE.Mesh(
    new THREE.PlaneGeometry(winW * 0.99, winH * 0.99),
    new THREE.MeshBasicMaterial({ map: makeTex(winCanvas, renderer), transparent: true, depthWrite: false })
  );
  winFace.position.z = winDepth / 2 + 0.14;
  winGroup.add(winFace);
  winGroup.position.set(0, -winH / 2, 1);   // top at y=0, bottom at -winH
  group.add(winGroup);
  coreObjs.push(winGroup);

  // a second glass block, same size as the window, sitting behind it
  const backGlass = new THREE.Mesh(roundedPlate(winW, winH, winDepth, 0.16), glass(0x16223a, 0.3));
  backGlass.position.set(0, -winH / 2, -1);
  group.add(backGlass);
  coreObjs.push(backGlass);

  // ---- content layers floating in front, inside the window body ----
  CONTENT.forEach((s) => {
    const w = WORLD_W;
    const h = s.h * PX;
    const c = document.createElement("canvas");
    c.width = TEX_W; c.height = s.h;
    s.draw(c.getContext("2d"));
    const sg = new THREE.Group();
    sg.add(plateMesh(w, h, s.color, 0.55));
    sg.add(faceMesh(w, h, makeTex(c, renderer)));
    const centerPx = s.topPx + s.h / 2;
    sg.position.set(0, -centerPx * PX, s.z);
    group.add(sg);
    coreObjs.push(sg);
  });

  // real product logo, extruded on Z (floats above the title bar)
  if (logoImg) {
    const lc = document.createElement("canvas");
    lc.width = 200; lc.height = 200;
    lc.getContext("2d").drawImage(logoImg, 0, 0, 200, 200);
    const ltex = new THREE.CanvasTexture(lc);
    ltex.colorSpace = THREE.SRGBColorSpace;
    ltex.anisotropy = renderer.capabilities.getMaxAnisotropy();
    const logoSize = 0.55;
    const lp = new THREE.Mesh(
      roundedPlate(logoSize, logoSize, DEPTH, 0.2),
      new THREE.MeshPhysicalMaterial({ color: 0x0158ff, metalness: 0.15, roughness: 0.3, clearcoat: 1, clearcoatRoughness: 0.2, envMapIntensity: 1.3 })
    );
    const lf = new THREE.Mesh(
      new THREE.PlaneGeometry(logoSize * 0.99, logoSize * 0.99),
      new THREE.MeshBasicMaterial({ map: ltex, transparent: true })
    );
    lf.position.z = 0.22;
    const lg = new THREE.Group();
    lg.add(lp); lg.add(lf);
    const lx = -WORLD_W / 2 + (69 / TEX_W) * WORLD_W;
    const ly = -55 * PX;
    lg.position.set(lx, ly, 1.5);
    group.add(lg);
  }

  // three round window buttons (larger) with operation icons
  {
    const btnMat = new THREE.MeshPhysicalMaterial({
      color: 0x2b3a58, metalness: 0.25, roughness: 0.35,
      clearcoat: 1, clearcoatRoughness: 0.25, envMapIntensity: 1.3,
    });
    const R = 0.16, H = DEPTH;
    const btnZ = 1.5;

    function iconCanvas(draw) {
      const c = document.createElement("canvas");
      c.width = c.height = 128;
      const g = c.getContext("2d");
      g.strokeStyle = "#dbe8ff"; g.fillStyle = "#dbe8ff";
      g.lineWidth = 10; g.lineCap = "round"; g.lineJoin = "round";
      draw(g);
      const t = new THREE.CanvasTexture(c);
      t.colorSpace = THREE.SRGBColorSpace;
      t.anisotropy = renderer.capabilities.getMaxAnisotropy();
      return t;
    }
    const drawRefresh = function (g) {
      g.beginPath(); g.arc(64, 64, 32, -0.55, Math.PI * 1.55); g.stroke();
      g.beginPath(); g.moveTo(96, 22); g.lineTo(96, 50); g.lineTo(68, 50); g.stroke();
    };
    const drawGear = function (g) {
      g.beginPath(); g.arc(64, 64, 16, 0, Math.PI * 2); g.stroke();
      for (let i = 0; i < 8; i++) {
        const a = (i / 8) * Math.PI * 2;
        g.beginPath();
        g.moveTo(64 + Math.cos(a) * 26, 64 + Math.sin(a) * 26);
        g.lineTo(64 + Math.cos(a) * 38, 64 + Math.sin(a) * 38);
        g.stroke();
      }
    };
    const drawLogout = function (g) {
      g.beginPath(); g.moveTo(40, 26); g.lineTo(30, 26); g.lineTo(30, 102); g.lineTo(40, 102); g.stroke();
      g.beginPath(); g.moveTo(54, 64); g.lineTo(96, 64); g.stroke();
      g.beginPath(); g.moveTo(82, 50); g.lineTo(96, 64); g.lineTo(82, 78); g.stroke();
    };
    const icons = [drawRefresh, drawGear, drawLogout];

    [830, 892, 954].forEach(function (cx, i) {
      const gGeo = new THREE.CylinderGeometry(R, R, H, 40);
      gGeo.rotateX(Math.PI / 2);
      const bm = new THREE.Mesh(gGeo, btnMat);
      const bx = -WORLD_W / 2 + (cx / TEX_W) * WORLD_W;
      const by = -54 * PX;
      bm.position.set(bx, by, btnZ);
      group.add(bm);

      const ip = new THREE.Mesh(
        new THREE.PlaneGeometry(R * 1.15, R * 1.15),
        new THREE.MeshBasicMaterial({ map: iconCanvas(icons[i]), transparent: true, depthWrite: false })
      );
      ip.position.set(bx, by, btnZ + H / 2 + 0.012);
      group.add(ip);
    });
  }

  // cloud-shaped feature chips: 3D glass, thickness, tilt with the product
  {
    function cloudShape(w, h) {
      const sh = new THREE.Shape();
      sh.moveTo(0.12 * w, 0.76 * h);
      sh.bezierCurveTo(0.0 * w, 0.76 * h, -0.01 * w, 0.54 * h, 0.13 * w, 0.5 * h);
      sh.bezierCurveTo(0.07 * w, 0.28 * h, 0.32 * w, 0.18 * h, 0.43 * w, 0.34 * h);
      sh.bezierCurveTo(0.5 * w, 0.12 * h, 0.76 * w, 0.12 * h, 0.82 * w, 0.34 * h);
      sh.bezierCurveTo(0.97 * w, 0.3 * h, 1.02 * w, 0.54 * h, 0.89 * w, 0.62 * h);
      sh.bezierCurveTo(0.99 * w, 0.8 * h, 0.78 * w, 0.86 * h, 0.7 * w, 0.76 * h);
      sh.lineTo(0.12 * w, 0.76 * h);
      sh.closePath();
      return sh;
    }
    function labelTex(text) {
      const c = document.createElement("canvas");
      c.width = 512; c.height = 256;
      const g = c.getContext("2d");
      g.fillStyle = "#eaf1ff";
      g.font = "700 84px " + FONT;
      g.textAlign = "center"; g.textBaseline = "middle";
      g.fillText(text, 256, 138);
      const t = new THREE.CanvasTexture(c);
      t.colorSpace = THREE.SRGBColorSpace;
      t.anisotropy = renderer.capabilities.getMaxAnisotropy();
      return t;
    }
    const cw = 1.6, ch = 1.0;
    const cloudGeo = new THREE.ExtrudeGeometry(cloudShape(cw, ch), {
      depth: DEPTH, bevelEnabled: true, bevelThickness: 0.03, bevelSize: 0.03, bevelSegments: 2, curveSegments: 20,
    });
    cloudGeo.center();
    const cloudMat = glass(0x3d6288, 0.8);
    const clouds = [
      ["P2P 直连", -WORLD_W / 2 - 0.5, -0.1, 2.0, 0.1],
      ["全平台", WORLD_W / 2 + 0.5, -winH * 0.28, 2.0, -0.1],
      ["无需注册", -WORLD_W / 2 - 0.45, -winH * 0.6, 2.1, 0.08],
      ["内网穿透", WORLD_W / 2 + 0.45, -winH * 0.88, 2.2, -0.08],
    ];
    clouds.forEach(function (c) {
      const mesh = new THREE.Mesh(cloudGeo, cloudMat);
      mesh.position.set(c[1], c[2], c[3]);
      mesh.rotation.y = c[4];
      const label = new THREE.Mesh(
        new THREE.PlaneGeometry(cw * 0.82, ch * 0.5),
        new THREE.MeshBasicMaterial({ map: labelTex(c[0]), transparent: true, depthWrite: false })
      );
      label.position.set(c[1], c[2], c[3] + DEPTH / 2 + 0.12);
      label.rotation.y = c[4];
      group.add(mesh);
      group.add(label);
    });
  }

  // center on everything (product + clouds) and leave margin for tilt
  group.updateMatrixWorld(true);
  const box3 = new THREE.Box3().setFromObject(group);
  const center = box3.getCenter(new THREE.Vector3());
  group.children.forEach(function (c) { c.position.sub(center); });

  const camera = new THREE.PerspectiveCamera(32, 1, 0.1, 100);
  const fit = () => {
    const bbox = new THREE.Box3().setFromObject(group);
    const size = bbox.getSize(new THREE.Vector3());
    const fov = (camera.fov * Math.PI) / 180;
    const aspect = camera.aspect || 1;
    const d = (Math.max(size.y / (2 * Math.tan(fov / 2)), size.x / (2 * Math.tan(fov / 2) * aspect)) * 1.06 + 1.0) * 1.08;
    camera.position.set(0, 0, d);
    camera.lookAt(0, 0, 0);
  };

  scene.add(new THREE.AmbientLight(0xbcd2ff, 0.8));
  const key = new THREE.DirectionalLight(0xffffff, 1.7); key.position.set(4, 7, 9); scene.add(key);
  const rim = new THREE.DirectionalLight(0x88ccff, 1.1); rim.position.set(-7, 3, 5); scene.add(rim);

  const baseRX = 0.12, baseRY = -0.2;
  const target = { rx: baseRX, ry: baseRY };
  let curRX = baseRX, curRY = baseRY;
  let reduce = false;
  try { reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches; } catch (e) {}

  function resize() {
    const parent = canvas.parentElement;
    const w = Math.max(1, parent ? parent.clientWidth : canvas.clientWidth);
    const h = Math.round(Math.min(720, Math.max(520, w * 1.24)));
    renderer.setSize(w, h, true);
    camera.aspect = w / h; camera.updateProjectionMatrix(); fit();
    renderer.render(scene, camera);
  }

  const host = canvas.closest(".hero") || canvas.parentElement;
  host.addEventListener("pointermove", function (e) {
    if (reduce) return;
    const r = canvas.getBoundingClientRect();
    if (r.width < 1) return;
    const nx = (e.clientX - (r.left + r.width / 2)) / (r.width / 2);
    const ny = (e.clientY - (r.top + r.height / 2)) / (r.height / 2);
    target.ry = baseRY + Math.max(-1, Math.min(1, nx)) * 0.38;
    target.rx = baseRX - Math.max(-1, Math.min(1, ny)) * 0.28;
    start();
  }, { passive: true });
  host.addEventListener("pointerleave", function () { target.rx = baseRX; target.ry = baseRY; start(); });

  let running = false, raf = 0, active = false;
  function loop() {
    curRX += (target.rx - curRX) * 0.12;
    curRY += (target.ry - curRY) * 0.12;
    group.rotation.x = curRX; group.rotation.y = curRY;
    renderer.render(scene, camera);
    if (Math.abs(curRX - target.rx) < 0.0008 && Math.abs(curRY - target.ry) < 0.0008 && !active) { running = false; return; }
    raf = requestAnimationFrame(loop);
  }
  function start() {
    if (running || reduce) return;
    active = true; running = true; raf = requestAnimationFrame(loop);
    setTimeout(function () { active = false; }, 80);
  }

  if (!reduce && "IntersectionObserver" in window) {
    const io = new IntersectionObserver(function (en) { en.forEach(function (x) { if (x.isIntersecting) start(); }); }, { threshold: 0.05 });
    io.observe(canvas);
  }
  const ro = new ResizeObserver(function () { resize(); });
  ro.observe(canvas.parentElement || canvas);

  resize();
  group.rotation.x = baseRX; group.rotation.y = baseRY;
  renderer.render(scene, camera);
}

function loadImage(src) {
  return new Promise(function (resolve) {
    var i = new Image();
    i.onload = function () { resolve(i); };
    i.onerror = function () { resolve(null); };
    i.src = src;
  });
}
function start() { loadImage("assets/snet-logo.svg").then(boot); }
if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", start);
else start();
