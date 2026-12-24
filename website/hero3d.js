import * as THREE from "./vendor/three/three.module.js";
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
  uniform float uTime;
  uniform vec2 uResolution;
  uniform float uAspect;
  uniform float uLine;
  uniform float uGlow;
  uniform float uRad;
  uniform float uBreathe;
  uniform vec2 uPointer;
  uniform float uPointerStrength;
  uniform float uBeamAlpha;
  uniform float uSweep;
  uniform float uConverge;
  uniform float uFocus;
  uniform float uRetract;

  float line(float d, float w) {
    return 1.0 - smoothstep(0.0, w, abs(d));
  }

  float soft(float d, float w) {
    float x = 1.0 - clamp(abs(d) / w, 0.0, 1.0);
    return x * x;
  }

  void main() {
    vec2 p = vec2(vUv.x, 1.0 - vUv.y);
    float r = length((p - vec2(0.5, 0.55)) * vec2(uAspect, 1.0));

    vec3 top = vec3(0.0275, 0.0392, 0.0706);    // #070a12
    vec3 bottom = vec3(0.0118, 0.0157, 0.0275); // near black
    vec3 col = mix(top, bottom, smoothstep(0.0, 0.95, r));
    col += vec3(0.020, 0.035, 0.080) * (1.0 - smoothstep(0.0, 0.85, r));

    vec2 baseC = vec2(0.5, 0.70);
    vec2 c = mix(baseC, uPointer, clamp(uPointerStrength, 0.0, 1.0));

    // Two faint cold bands: edges at mid-height, meeting at the pointer.
    float startY = 0.55;
    float dy = c.y - startY;
    float denom = (dy >= 0.0 ? 1.0 : -1.0) * max(abs(dy), 0.02);
    float t = clamp((p.y - startY) / denom, 0.0, 1.0);
    t = t * t * (3.0 - 2.0 * t);
    float reveal = smoothstep(0.0, 0.16, uSweep * 1.15 - t);
    float exitMask = smoothstep(0.0, 0.14, t - (uRetract * 1.15 - 0.15));
    float wob = sin(t * 6.283185 + uTime * 0.9) * 0.014;
    float xL = mix(0.0, c.x, t) + wob * (0.35 + 0.65 * t);
    float xR = mix(1.0, c.x, t) - wob * (0.35 + 0.65 * t);

    float yMin = min(startY, c.y);
    float yMax = max(startY, c.y);
    float yMask =
      smoothstep(yMin - 0.05, yMin + 0.01, p.y) *
      (1.0 - smoothstep(yMax - 0.01, yMax + 0.05, p.y));
    float lL = line(p.x - xL, uLine) * yMask;
    float lR = line(p.x - xR, uLine) * yMask;
    float gL = soft(p.x - xL, uGlow) * yMask;
    float gR = soft(p.x - xR, uGlow) * yMask;

    vec3 cold = vec3(0.55, 0.72, 1.0);
    col += cold * (lL + lR) * 0.18 * uBeamAlpha * reveal * exitMask;
    col += cold * (gL + gR) * 0.07 * uBeamAlpha * reveal * exitMask;

    // Brighter blue line continues down-right and fades.
    float to = clamp((p.y - c.y) / 0.30, 0.0, 1.0);
    float xO = c.x + to * 0.12 + sin(to * 3.14159 + uTime * 0.7) * 0.005;
    float outMask = smoothstep(c.y, c.y + 0.02, p.y) * (1.0 - smoothstep(0.95, 1.0, p.y));
    float outExit = 1.0 - smoothstep(0.0, 0.16, to - (1.0 - uRetract));
    float lO = line(p.x - xO, uLine * 0.55) * outMask * outExit;
    float gO = soft(p.x - xO, uGlow) * outMask * outExit;
    col += vec3(0.35, 0.58, 1.0) * (lO * 0.30 + gO * 0.08) * uBeamAlpha * uConverge;

    // Compact blue-white convergence with a 4.5s breathing scale.
    vec2 dc = (p - c) * uResolution;
    float d = length(dc) / uRad;
    float glow = (1.0 - smoothstep(0.0, 1.0, d));
    glow *= glow;
    float core = (1.0 - smoothstep(0.0, 0.18, d));
    core *= core;
    col += vec3(0.16, 0.35, 0.90) * glow * 0.65 * uConverge * (1.0 + 0.9 * uFocus) * uBreathe;
    col += vec3(0.78, 0.88, 1.0) * core * 0.85 * uConverge * (1.0 + 1.6 * uFocus) * uBreathe;

    col *= 1.0 - 0.30 * smoothstep(0.70, 1.20, r);
    gl_FragColor = vec4(col, 1.0);
  }
`;
const PARTICLE_VERT = `
  attribute float aSize;
  attribute float aAlpha;
  attribute vec3 aColor;
  attribute float aFlow;
  varying float vAlpha;
  varying vec3 vColor;
  uniform float uPixelRatio;
  uniform float uFlowAlpha;

  void main() {
    vAlpha = aAlpha * mix(1.0, uFlowAlpha, aFlow);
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
    if (alpha < 0.01) discard;
    gl_FragColor = vec4(vColor, alpha);
  }
`;
const DISSIPATE_SECONDS = 0.75;
const MAX_SPEED = 340;
const GATHER_SECONDS = 3.2;
const HOLD_SECONDS = 3.6;
const RELEASE_SECONDS = 1.15;
const GAP_SECONDS = 1.9;
const CLICK_RELEASE_SECONDS = 0.55;
const CLICK_GAP_SECONDS = 1.1;
function makeParticle(w, h) {
    const angle = Math.random() * Math.PI * 2;
    const speed = 10 + Math.random() * 10;
    const base = 1.8 + Math.random() * 2.0;
    return {
        x: Math.random() * w,
        y: Math.random() * h,
        vx: Math.cos(angle) * speed,
        vy: Math.sin(angle) * speed,
        state: 0,
        life: 0,
        base,
        size: base,
        alpha: 0.44 + Math.random() * 0.16,
        warmth: 0,
        seed: Math.random() * 1000,
        flow: false,
        t: 0,
        side: 1,
        flowSpeed: 0,
    };
}
function makeFlowParticle(side) {
    const base = 1.15 + Math.random() * 1.35;
    return {
        x: 0,
        y: 0,
        vx: 0,
        vy: 0,
        state: 0,
        life: 0,
        base,
        size: base,
        alpha: 0,
        warmth: 0,
        seed: Math.random() * 1000,
        flow: true,
        t: Math.random() * 0.9,
        side,
        flowSpeed: 0.16 + Math.random() * 0.12,
    };
}
function bootHeroBackground() {
    const canvasRef = { current: document.getElementById("hero-canvas") };
    {
        const canvas = canvasRef.current;
        if (!canvas)
            return;
        let renderer;
        try {
            renderer = new THREE.WebGLRenderer({
                canvas,
                antialias: false,
                alpha: false,
                powerPreference: "high-performance",
            });
        }
        catch {
            return;
        }
        const scene = new THREE.Scene();
        const camera = new THREE.OrthographicCamera(0, 1, 1, 0, -10, 10);
        const bgGeometry = new THREE.PlaneGeometry(1, 1);
        const bgMaterial = new THREE.ShaderMaterial({
            uniforms: {
                uTime: { value: 0 },
                uResolution: { value: new THREE.Vector2(1, 1) },
                uAspect: { value: 1 },
                uLine: { value: 0.001 },
                uGlow: { value: 0.01 },
                uRad: { value: 76 },
                uBreathe: { value: 1 },
                uPointer: { value: new THREE.Vector2(0.5, 0.70) },
                uPointerStrength: { value: 0 },
                uBeamAlpha: { value: 0 },
                uSweep: { value: 0 },
                uConverge: { value: 0 },
                uFocus: { value: 0 },
                uRetract: { value: 0 },
            },
            vertexShader: BG_VERT,
            fragmentShader: BG_FRAG,
            depthTest: false,
            depthWrite: false,
        });
        const bgMesh = new THREE.Mesh(bgGeometry, bgMaterial);
        bgMesh.frustumCulled = false;
        bgMesh.position.z = -1;
        scene.add(bgMesh);
        const motionQuery = window.matchMedia("(prefers-reduced-motion: reduce)");
        let reduced = motionQuery.matches;
        let isMobile = window.innerWidth < 768;
        let field = isMobile ? 170 : 220;
        const flowCount = reduced ? 0 : isMobile ? 36 : 90;
        const count = reduced ? 80 : isMobile ? 110 : 360;
        const ambientCount = count - flowCount;
        const geometry = new THREE.BufferGeometry();
        const positions = new Float32Array(count * 3);
        const sizes = new Float32Array(count);
        const alphas = new Float32Array(count);
        const colors = new Float32Array(count * 3);
        const flowFlags = new Float32Array(count);
        const particles = [];
        const cold = { r: 0.62, g: 0.72, b: 0.88 };
        const warm = { r: 0.72, g: 0.83, b: 1.0 };
        let width = Math.max(1, canvas.clientWidth || window.innerWidth);
        let height = Math.max(1, canvas.clientHeight || window.innerHeight);
        for (let i = 0; i < count; i += 1) {
            const p = i < ambientCount
                ? makeParticle(width, height)
                : makeFlowParticle(i % 2 === 0 ? -1 : 1);
            particles.push(p);
            flowFlags[i] = p.flow ? 1 : 0;
            colors[i * 3] = cold.r;
            colors[i * 3 + 1] = cold.g;
            colors[i * 3 + 2] = cold.b;
        }
        geometry.setAttribute("position", new THREE.BufferAttribute(positions, 3));
        geometry.setAttribute("aSize", new THREE.BufferAttribute(sizes, 1));
        geometry.setAttribute("aAlpha", new THREE.BufferAttribute(alphas, 1));
        geometry.setAttribute("aColor", new THREE.BufferAttribute(colors, 3));
        geometry.setAttribute("aFlow", new THREE.BufferAttribute(flowFlags, 1));
        const particleMaterial = new THREE.ShaderMaterial({
            uniforms: {
                uPixelRatio: { value: 1 },
                uFlowAlpha: { value: 1 },
            },
            vertexShader: PARTICLE_VERT,
            fragmentShader: PARTICLE_FRAG,
            transparent: true,
            depthTest: false,
            depthWrite: false,
            blending: THREE.AdditiveBlending,
        });
        const points = new THREE.Points(geometry, particleMaterial);
        points.frustumCulled = false;
        scene.add(points);
        const pointer = {
            x: width * 0.5,
            y: height * 0.5,
            tx: width * 0.5,
            ty: height * 0.5,
            active: false,
            strength: 0,
        };
        let touchDown = false;
        const dustCount = isMobile ? 40 : 80;
        const dustPositions = new Float32Array(dustCount * 3);
        const dustSizes = new Float32Array(dustCount);
        const dustAlphas = new Float32Array(dustCount);
        const dustColors = new Float32Array(dustCount * 3);
        const dustFlowFlags = new Float32Array(dustCount);
        const dustParticles = Array.from({ length: dustCount }, () => ({
            x: 0,
            y: 0,
            angle: 0,
            radius: 0,
            angularSpeed: 0,
            radialSpeed: 0,
            radialAccel: 0,
            maxRadialSpeed: 0,
            life: 0,
            maxLife: 1,
            base: 1,
            size: 1,
            baseAlpha: 0,
            warmth: 0,
        }));
        const dustGeometry = new THREE.BufferGeometry();
        dustGeometry.setAttribute("position", new THREE.BufferAttribute(dustPositions, 3));
        dustGeometry.setAttribute("aSize", new THREE.BufferAttribute(dustSizes, 1));
        dustGeometry.setAttribute("aAlpha", new THREE.BufferAttribute(dustAlphas, 1));
        dustGeometry.setAttribute("aColor", new THREE.BufferAttribute(dustColors, 3));
        dustGeometry.setAttribute("aFlow", new THREE.BufferAttribute(dustFlowFlags, 1));
        const dustMaterial = new THREE.ShaderMaterial({
            uniforms: {
                uPixelRatio: { value: 1 },
                uFlowAlpha: { value: 1 },
            },
            vertexShader: PARTICLE_VERT,
            fragmentShader: PARTICLE_FRAG,
            transparent: true,
            depthTest: false,
            depthWrite: false,
            blending: THREE.AdditiveBlending,
        });
        const dustPoints = new THREE.Points(dustGeometry, dustMaterial);
        dustPoints.frustumCulled = false;
        scene.add(dustPoints);
        const cycle = {
            phase: "gather",
            elapsed: 0,
            gapSeconds: GAP_SECONDS,
        };
        const resetFlowParticles = () => {
            for (let i = 0; i < particles.length; i += 1) {
                const p = particles[i];
                if (!p.flow)
                    continue;
                p.t = 0;
                p.state = 0;
                p.life = 0;
                p.vx = 0;
                p.vy = 0;
                p.alpha = 0;
                p.size = p.base;
                p.warmth = 0;
            }
        };
        const getCenter = () => ({
            x: 0.5 + (pointer.x / width - 0.5) * pointer.strength,
            y: 0.70 + (1 - pointer.y / height - 0.70) * pointer.strength,
        });
        const spawnConvergenceDust = () => {
            if (reduced)
                return;
            const center = getCenter();
            const cxPx = center.x * width;
            const cyPx = (1 - center.y) * height;
            for (let i = 0; i < dustParticles.length; i += 1) {
                const d = dustParticles[i];
                const angle = Math.random() * Math.PI * 2;
                const radius = 4 + Math.pow(Math.random(), 0.75) * 50;
                const radiusNorm = radius / 54;
                d.angle = angle - radius * 0.03;
                d.radius = radius;
                d.angularSpeed =
                    -(1.6 + (1 - radiusNorm) * 2.6 + Math.random() * 0.8);
                d.radialSpeed = 60 + Math.random() * 100;
                d.radialAccel = 450 + Math.random() * 500;
                d.maxRadialSpeed = 650 + Math.random() * 400;
                d.x = cxPx + Math.cos(d.angle) * radius;
                d.y = cyPx + Math.sin(d.angle) * radius;
                d.maxLife = 1.8 + Math.random() * 0.25;
                d.life = d.maxLife;
                d.base = 2.4 + Math.random() * 2.8;
                d.size = d.base;
                d.baseAlpha = 0.75 + Math.random() * 0.25;
                d.warmth = 0.68 + Math.random() * 0.32;
            }
        };
        const enterPhase = (phase, gapSeconds = GAP_SECONDS) => {
            cycle.phase = phase;
            cycle.elapsed = 0;
            cycle.gapSeconds = gapSeconds;
            if (phase === "gather")
                resetFlowParticles();
        };
        const finishRetract = () => {
            spawnConvergenceDust();
            enterPhase("gap", cycle.phase === "click" ? CLICK_GAP_SECONDS : GAP_SECONDS);
        };
        const triggerReform = () => {
            if (reduced)
                return;
            if (cycle.phase === "gap") {
                enterPhase("gather");
                return;
            }
            enterPhase("click");
        };
        resetFlowParticles();
        const resize = () => {
            const parent = canvas.parentElement;
            const nextWidth = Math.max(1, parent?.clientWidth || canvas.clientWidth || window.innerWidth);
            const nextHeight = Math.max(1, parent?.clientHeight || canvas.clientHeight || window.innerHeight);
            const scaleX = nextWidth / width;
            const scaleY = nextHeight / height;
            width = nextWidth;
            height = nextHeight;
            isMobile = window.innerWidth < 768;
            field = isMobile ? 170 : 220;
            for (let i = 0; i < particles.length; i += 1) {
                const p = particles[i];
                p.x *= scaleX;
                p.y *= scaleY;
            }
            pointer.x *= scaleX;
            pointer.y *= scaleY;
            pointer.tx *= scaleX;
            pointer.ty *= scaleY;
            const baseDpr = Math.min(window.devicePixelRatio || 1, 1.5);
            const targetPixels = isMobile ? 520000 : 380000;
            const rawPixels = width * height * baseDpr * baseDpr;
            const dpr = Math.max(0.55, baseDpr * Math.min(1, Math.sqrt(targetPixels / rawPixels)));
            renderer.setPixelRatio(dpr);
            renderer.setSize(width, height, false);
            camera.left = 0;
            camera.right = width;
            camera.top = height;
            camera.bottom = 0;
            camera.updateProjectionMatrix();
            bgMesh.position.set(width / 2, height / 2, -1);
            bgMesh.scale.set(width, height, 1);
            bgMaterial.uniforms.uResolution.value.set(width, height);
            bgMaterial.uniforms.uAspect.value = width / height;
            bgMaterial.uniforms.uLine.value = (isMobile ? 7 : 14) / width;
            bgMaterial.uniforms.uGlow.value = (isMobile ? 24 : 44) / width;
            bgMaterial.uniforms.uRad.value = Math.sqrt(0.035 * width * height / Math.PI);
            particleMaterial.uniforms.uPixelRatio.value = dpr;
        };
        const setPointer = (clientX, clientY) => {
            const rect = canvas.getBoundingClientRect();
            const x = clientX - rect.left;
            const y = rect.bottom - clientY;
            if (x < 0 || x > rect.width || y < 0 || y > rect.height) {
                pointer.active = false;
                return false;
            }
            pointer.tx = x;
            pointer.ty = y;
            pointer.active = true;
            pointer.strength = 1;
            return true;
        };
        const deactivate = () => {
            pointer.active = false;
        };
        const onPointerMove = (event) => {
            if (event.pointerType === "touch" && !touchDown)
                return;
            setPointer(event.clientX, event.clientY);
        };
        const onPointerDown = (event) => {
            if (event.pointerType === "mouse" && event.button !== 0)
                return;
            const target = event.target;
            if (target?.closest("a, button, input, textarea, select, [role='button']")) {
                return;
            }
            if (!setPointer(event.clientX, event.clientY))
                return;
            if (event.pointerType === "touch")
                touchDown = true;
            triggerReform();
        };
        const onPointerUp = (event) => {
            if (event.pointerType === "touch") {
                touchDown = false;
                deactivate();
            }
        };
        const onLeave = () => deactivate();
        window.addEventListener("pointermove", onPointerMove, { passive: true });
        window.addEventListener("pointerdown", onPointerDown, { passive: true });
        window.addEventListener("pointerup", onPointerUp, { passive: true });
        window.addEventListener("pointercancel", onPointerUp, { passive: true });
        window.addEventListener("blur", onLeave);
        document.documentElement.addEventListener("mouseleave", onLeave);
        window.addEventListener("resize", resize);
        const resizeObserver = new ResizeObserver(resize);
        if (canvas.parentElement)
            resizeObserver.observe(canvas.parentElement);
        const onMotionChange = (event) => {
            reduced = event.matches;
        };
        motionQuery.addEventListener?.("change", onMotionChange);
        resize();
        const respawn = (p) => {
            let x = 0;
            let y = 0;
            for (let attempt = 0; attempt < 12; attempt += 1) {
                x = Math.random() * width;
                y = Math.random() * height;
                if (pointer.strength < 0.1 ||
                    Math.hypot(x - pointer.x, y - pointer.y) > field * 0.7) {
                    break;
                }
            }
            const angle = Math.random() * Math.PI * 2;
            const speed = 10 + Math.random() * 10;
            const base = 1.8 + Math.random() * 2.0;
            p.x = x;
            p.y = y;
            p.vx = Math.cos(angle) * speed;
            p.vy = Math.sin(angle) * speed;
            p.state = 0;
            p.life = 0;
            p.base = base;
            p.size = base;
            p.alpha = 0.44 + Math.random() * 0.16;
            p.warmth = 0;
            p.seed = Math.random() * 1000;
        };
        const respawnFlow = (p) => {
            p.t = 0;
            p.state = 0;
            p.life = 0;
            p.vx = 0;
            p.vy = 0;
            p.alpha = 0;
            p.size = p.base;
            p.warmth = 0;
        };
        const smoothstep = (edge0, edge1, x) => {
            const t = Math.max(0, Math.min(1, (x - edge0) / Math.max(0.0001, edge1 - edge0)));
            return t * t * (3 - 2 * t);
        };
        const updateCycle = (delta) => {
            if (reduced)
                return;
            cycle.elapsed += delta;
            if (cycle.phase === "gather" && cycle.elapsed >= GATHER_SECONDS) {
                enterPhase("hold");
            }
            else if (cycle.phase === "hold" && cycle.elapsed >= HOLD_SECONDS) {
                enterPhase("release");
            }
            else if (cycle.phase === "release" && cycle.elapsed >= RELEASE_SECONDS) {
                finishRetract();
            }
            else if (cycle.phase === "gap" && cycle.elapsed >= cycle.gapSeconds) {
                enterPhase("gather");
            }
            else if (cycle.phase === "click" &&
                cycle.elapsed >= CLICK_RELEASE_SECONDS) {
                finishRetract();
            }
        };
        let raf = 0;
        let last = performance.now();
        let time = 0;
        let inView = true;
        const viewObserver = "IntersectionObserver" in window
            ? new IntersectionObserver((entries) => {
                entries.forEach((entry) => {
                    inView = entry.isIntersecting;
                });
            }, { threshold: 0.02 })
            : null;
        if (viewObserver) {
            viewObserver.observe(canvas);
        }
        const animate = (now) => {
            if (!inView || document.hidden) {
                last = now;
                raf = requestAnimationFrame(animate);
                return;
            }
            const dt = Math.min(0.05, (now - last) / 1000);
            last = now;
            time += dt * (reduced ? 0.2 : 1);
            pointer.x += (pointer.tx - pointer.x) * Math.min(1, dt * 12);
            pointer.y += (pointer.ty - pointer.y) * Math.min(1, dt * 12);
            if (reduced) {
                pointer.strength = 0;
            }
            else if (pointer.active) {
                pointer.strength = Math.min(1, pointer.strength + dt * 3);
            }
            else {
                pointer.strength = Math.max(0, pointer.strength - dt / 1.2);
            }
            bgMaterial.uniforms.uPointer.value.set(pointer.x / width, 1 - pointer.y / height);
            bgMaterial.uniforms.uPointerStrength.value = pointer.strength;
            dustPoints.visible = !reduced;
            const bgUniforms = bgMaterial.uniforms;
            if (reduced) {
                bgUniforms.uBeamAlpha.value = 1;
                bgUniforms.uSweep.value = 1;
                bgUniforms.uConverge.value = 1;
                bgUniforms.uFocus.value = 0;
                bgUniforms.uRetract.value = 0;
                particleMaterial.uniforms.uFlowAlpha.value = 0;
            }
            else {
                updateCycle(dt);
                const phase = cycle.phase;
                if (phase === "gather") {
                    const p = Math.min(1, cycle.elapsed / GATHER_SECONDS);
                    bgUniforms.uBeamAlpha.value = 1;
                    bgUniforms.uSweep.value = p;
                    bgUniforms.uConverge.value = smoothstep(0.12, 0.95, p);
                    bgUniforms.uFocus.value = 0;
                    bgUniforms.uRetract.value = 0;
                    particleMaterial.uniforms.uFlowAlpha.value = 1;
                }
                else if (phase === "hold") {
                    bgUniforms.uBeamAlpha.value = 1;
                    bgUniforms.uSweep.value = 1;
                    bgUniforms.uConverge.value = 1;
                    bgUniforms.uFocus.value =
                        0.5 * Math.sin(Math.PI * Math.min(1, cycle.elapsed / 0.8));
                    bgUniforms.uRetract.value = 0;
                    particleMaterial.uniforms.uFlowAlpha.value = 1;
                }
                else if (phase === "release" || phase === "click") {
                    const duration = phase === "click" ? CLICK_RELEASE_SECONDS : RELEASE_SECONDS;
                    const p = Math.min(1, cycle.elapsed / duration);
                    bgUniforms.uBeamAlpha.value = 1;
                    bgUniforms.uSweep.value = 1;
                    bgUniforms.uConverge.value = 1;
                    bgUniforms.uFocus.value = 0;
                    bgUniforms.uRetract.value = p;
                    particleMaterial.uniforms.uFlowAlpha.value = 1;
                }
                else {
                    const p = Math.min(1, cycle.elapsed / cycle.gapSeconds);
                    bgUniforms.uBeamAlpha.value = 0;
                    bgUniforms.uSweep.value = 0;
                    bgUniforms.uConverge.value = 1 - smoothstep(0.15, 1.0, p);
                    bgUniforms.uFocus.value = 0;
                    bgUniforms.uRetract.value = 1;
                    particleMaterial.uniforms.uFlowAlpha.value = 0;
                }
            }
            const cX = 0.5 + (pointer.x / width - 0.5) * pointer.strength;
            const cY = 0.70 + (1 - pointer.y / height - 0.70) * pointer.strength;
            const bandDy = cY - 0.55;
            const bandDenom = (bandDy >= 0 ? 1 : -1) * Math.max(Math.abs(bandDy), 0.02);
            for (let i = 0; i < particles.length; i += 1) {
                const p = particles[i];
                if (reduced) {
                    p.x += p.vx * dt * 0.05;
                    p.y += p.vy * dt * 0.05;
                    p.warmth = 0;
                    p.alpha = 0.28;
                    p.size = p.base;
                }
                else if (p.flow) {
                    if (p.state === 3) {
                        p.life -= dt;
                        const fade = Math.max(0, Math.min(1, p.life / 0.6));
                        p.x += p.vx * dt;
                        p.y += p.vy * dt;
                        p.vx *= 0.96;
                        p.vy *= 0.96;
                        p.alpha = fade;
                        p.size = p.base * (1.3 - 0.4 * fade);
                        p.warmth = 1;
                        if (p.life <= 0)
                            respawnFlow(p);
                    }
                    else {
                        p.t += p.flowSpeed * dt;
                        if (p.t >= 1) {
                            p.state = 3;
                            p.life = 0.55 + Math.random() * 0.25;
                            p.x = cX * width + (Math.random() - 0.5) * 10;
                            p.y = (1 - cY) * height + (Math.random() - 0.5) * 10;
                            const angle = Math.random() * Math.PI * 2;
                            const speed = 40 + Math.random() * 90;
                            p.vx = Math.cos(angle) * speed;
                            p.vy = Math.sin(angle) * speed;
                            p.alpha = 1;
                            p.size = p.base * 1.35;
                            p.warmth = 1;
                        }
                        else {
                            const ts = p.t * p.t * (3 - 2 * p.t);
                            const wob = Math.sin(ts * Math.PI * 2 + time * 0.9) * 0.014;
                            const xNorm = p.side === -1
                                ? cX * ts + wob * (0.35 + 0.65 * ts)
                                : 1 + (cX - 1) * ts - wob * (0.35 + 0.65 * ts);
                            const yNorm = 0.55 + bandDenom * p.t;
                            p.x = xNorm * width;
                            p.y = (1 - yNorm) * height;
                            p.alpha = (0.35 + 0.4 * p.t) * Math.min(1, p.t * 10);
                            p.size = p.base * (0.8 + 0.4 * p.t);
                            p.warmth = p.t;
                            p.state = 0;
                        }
                    }
                }
                else if (p.state === 2) {
                    p.life -= dt;
                    const t = 1 - Math.max(0, p.life) / DISSIPATE_SECONDS;
                    p.x += p.vx * dt;
                    p.y += p.vy * dt;
                    p.vx *= 0.97;
                    p.vy *= 0.97;
                    p.warmth = 1;
                    p.alpha =
                        t < 0.12 ? 1 : Math.max(0, 0.9 * (1 - (t - 0.12) / 0.88));
                    p.size =
                        p.base *
                            (1 + 0.9 * Math.sin(Math.PI * Math.min(1, t))) *
                            Math.max(0, 1 - t * 0.8);
                    if (p.life <= 0)
                        respawn(p);
                }
                else {
                    const dx = pointer.x - p.x;
                    const dy = pointer.y - p.y;
                    const distance = Math.hypot(dx, dy) || 0.001;
                    const inField = pointer.strength > 0.01 && distance < field;
                    if (inField) {
                        const pull = 1 - distance / field;
                        const dirX = dx / distance;
                        const dirY = dy / distance;
                        const accel = (220 + 980 * pull) * pointer.strength;
                        const tangent = (180 + 620 * pull) * pointer.strength;
                        p.vx += (dirX * accel - dirY * tangent) * dt;
                        p.vy += (dirY * accel + dirX * tangent) * dt;
                        const speed = Math.hypot(p.vx, p.vy);
                        if (speed > MAX_SPEED) {
                            p.vx *= MAX_SPEED / speed;
                            p.vy *= MAX_SPEED / speed;
                        }
                        p.warmth = Math.min(1, p.warmth + dt * 3.5 + pull * 0.015);
                        p.alpha = 0.58 + 0.38 * p.warmth;
                        p.size = p.base + 0.7 * p.warmth;
                        p.state = 1;
                        if (distance < 22 && pointer.strength > 0.5) {
                            p.state = 2;
                            p.life = DISSIPATE_SECONDS;
                            p.warmth = 1;
                            p.alpha = 1;
                            p.size = p.base * 1.2;
                            const speedOut = 80 + Math.random() * 120;
                            const outX = -dirX;
                            const outY = -dirY;
                            p.vx = outX * speedOut;
                            p.vy = outY * speedOut;
                            if (Math.abs(outX) + Math.abs(outY) < 0.1) {
                                const angle = Math.random() * Math.PI * 2;
                                p.vx = Math.cos(angle) * speedOut;
                                p.vy = Math.sin(angle) * speedOut;
                            }
                        }
                    }
                    else {
                        const speed = Math.hypot(p.vx, p.vy) || 1;
                        const targetSpeed = 10 + (p.seed % 11);
                        p.vx += ((p.vx / speed) * targetSpeed - p.vx) * dt * 0.5;
                        p.vy += ((p.vy / speed) * targetSpeed - p.vy) * dt * 0.5;
                        p.vx += Math.sin(time * 0.35 + p.seed) * 3 * dt;
                        p.vy += Math.cos(time * 0.3 + p.seed) * 3 * dt;
                        p.warmth = Math.max(0, p.warmth - dt * 1.5);
                        p.alpha =
                            0.44 +
                                0.16 * (0.5 + 0.5 * Math.sin(time * 0.4 + p.seed)) +
                                0.15 * p.warmth;
                        p.size = p.base;
                        p.state = 0;
                    }
                    p.x += p.vx * dt;
                    p.y += p.vy * dt;
                }
                if (!p.flow) {
                    if (p.x < -20)
                        p.x = width + 20;
                    if (p.x > width + 20)
                        p.x = -20;
                    if (p.y < -20)
                        p.y = height + 20;
                    if (p.y > height + 20)
                        p.y = -20;
                }
                const warmth = reduced ? 0 : p.warmth;
                const r = cold.r + (warm.r - cold.r) * warmth;
                const g = cold.g + (warm.g - cold.g) * warmth;
                const b = cold.b + (warm.b - cold.b) * warmth;
                positions[i * 3] = p.x;
                positions[i * 3 + 1] = p.y;
                positions[i * 3 + 2] = 0;
                sizes[i] = p.size;
                alphas[i] = p.alpha;
                colors[i * 3] = r;
                colors[i * 3 + 1] = g;
                colors[i * 3 + 2] = b;
            }
            const dustCenter = getCenter();
            const dustCx = dustCenter.x * width;
            const dustCy = (1 - dustCenter.y) * height;
            for (let i = 0; i < dustParticles.length; i += 1) {
                const d = dustParticles[i];
                if (d.life > 0) {
                    d.life -= dt;
                    const fade = Math.max(0, d.life / d.maxLife);
                    const grow = 1 - fade;
                    d.angle += d.angularSpeed * dt;
                    d.radialSpeed = Math.min(d.maxRadialSpeed, d.radialSpeed + d.radialAccel * dt);
                    d.radius += d.radialSpeed * dt;
                    d.angularSpeed *= Math.max(0, 1 - dt * 0.4);
                    d.x = dustCx + Math.cos(d.angle) * d.radius;
                    d.y = dustCy + Math.sin(d.angle) * d.radius;
                    d.size = d.base * (1 + 0.35 * Math.sin(Math.PI * grow));
                    const appear = smoothstep(0.0, 0.16, grow);
                    dustAlphas[i] =
                        d.baseAlpha * Math.pow(fade, 0.35) * appear;
                    const r = cold.r + (warm.r - cold.r) * d.warmth;
                    const g = cold.g + (warm.g - cold.g) * d.warmth;
                    const b = cold.b + (warm.b - cold.b) * d.warmth;
                    dustColors[i * 3] = r;
                    dustColors[i * 3 + 1] = g;
                    dustColors[i * 3 + 2] = b;
                }
                else {
                    dustAlphas[i] = 0;
                }
                dustPositions[i * 3] = d.x;
                dustPositions[i * 3 + 1] = d.y;
                dustPositions[i * 3 + 2] = 0;
                dustSizes[i] = d.size;
            }
            geometry.getAttribute("position").needsUpdate = true;
            geometry.getAttribute("aSize").needsUpdate = true;
            geometry.getAttribute("aAlpha").needsUpdate = true;
            geometry.getAttribute("aColor").needsUpdate = true;
            dustGeometry.getAttribute("position").needsUpdate = true;
            dustGeometry.getAttribute("aSize").needsUpdate = true;
            dustGeometry.getAttribute("aAlpha").needsUpdate = true;
            dustGeometry.getAttribute("aColor").needsUpdate = true;
            bgMaterial.uniforms.uTime.value = time;
            bgMaterial.uniforms.uBreathe.value = 1 + 0.05 * Math.sin(time * 1.396);
            particleMaterial.uniforms.uPixelRatio.value = renderer.getPixelRatio();
            dustMaterial.uniforms.uPixelRatio.value = renderer.getPixelRatio();
            renderer.render(scene, camera);
            raf = requestAnimationFrame(animate);
        };
        raf = requestAnimationFrame(animate);
        return () => {
            cancelAnimationFrame(raf);
            viewObserver?.disconnect();
            resizeObserver.disconnect();
            window.removeEventListener("resize", resize);
            window.removeEventListener("pointermove", onPointerMove);
            window.removeEventListener("pointerdown", onPointerDown);
            window.removeEventListener("pointerup", onPointerUp);
            window.removeEventListener("pointercancel", onPointerUp);
            window.removeEventListener("blur", onLeave);
            document.documentElement.removeEventListener("mouseleave", onLeave);
            motionQuery.removeEventListener?.("change", onMotionChange);
            geometry.dispose();
            dustGeometry.dispose();
            bgGeometry.dispose();
            bgMaterial.dispose();
            particleMaterial.dispose();
            dustMaterial.dispose();
            renderer.dispose();
        };
    }
}
if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", bootHeroBackground);
}
else {
    bootHeroBackground();
}
