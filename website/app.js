(function () {
  "use strict";

  var ZH = "zh";
  var EN = "en";

  function applyLang(lang) {
    lang = lang === EN ? EN : ZH;
    var el = document.documentElement;
    el.lang = lang === EN ? "en" : "zh-CN";
    el.setAttribute("data-lang", lang);

    document.querySelectorAll("[data-zh]").forEach(function (node) {
      var value = node.getAttribute("data-" + lang);
      if (value != null) node.textContent = value;
    });

    document.querySelectorAll("[data-lang-btn]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", String(btn.getAttribute("data-lang-btn") === lang));
    });

    var title = el.getAttribute("data-title-" + lang);
    if (title) document.title = title;
    var desc = el.getAttribute("data-desc-" + lang);
    var meta = document.querySelector('meta[name="description"]');
    if (desc && meta) meta.setAttribute("content", desc);

    try {
      localStorage.setItem("snet-lang", lang);
    } catch (e) {
      /* storage may be blocked; ignore */
    }
  }

  var saved = null;
  try {
    saved = localStorage.getItem("snet-lang");
  } catch (e) {
    saved = null;
  }
  var navLang = (navigator.language || "zh").toLowerCase();
  var initial = saved || (navLang.indexOf("zh") === 0 ? ZH : navLang.indexOf("en") === 0 ? EN : ZH);
  applyLang(initial);

  document.querySelectorAll("[data-lang-btn]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      applyLang(btn.getAttribute("data-lang-btn"));
    });
  });

  /* Platform detection */
  var ua = navigator.userAgent || "";
  var isIOS =
    /iPad|iPhone|iPod/.test(ua) ||
    (/Macintosh/.test(ua) && "ontouchend" in document);
  var os = null;

  if (/Android/i.test(ua)) {
    os = "android";
  } else if (isIOS) {
    os = null; /* no native iOS app */
  } else if (/Windows/i.test(ua)) {
    os = "win";
  } else if (/Mac OS X|Macintosh/i.test(ua)) {
    os = "mac";
  } else if (/Linux|X11|CrOS/i.test(ua)) {
    os = "linux";
  }

  if (isIOS) {
    var hint = document.getElementById("ios-hint");
    if (hint) hint.classList.add("is-shown");
  }

  if (os) {
    var card = document.querySelector('.platform[data-os="' + os + '"]');
    if (card) {
      card.classList.add("is-detected");
      var badge = card.querySelector(".badge-detected");
      if (badge) badge.hidden = false;
    }
  }

  /* Two-perspective console: creator / member. Activates only on the homepage
     and only when both images exist. */
  var consoleImg = document.getElementById("console-img");
  var consoleTabs = document.getElementById("console-tabs");

  if (consoleImg && location.protocol !== "file:") {
    var probe = function (src) {
      return fetch(src, { method: "HEAD" })
        .then(function (r) { return r.ok; })
        .catch(function () { return false; });
    };
    var CONSOLE = {
      creator: "assets/console-creator.png",
      member: "assets/console-member.png"
    };

    Promise.all([probe(CONSOLE.creator), probe(CONSOLE.member)]).then(function (res) {
      var available = [];
      if (res[0]) available.push("creator");
      if (res[1]) available.push("member");
      if (available.length === 0) return;

      function show(view) {
        consoleImg.src = CONSOLE[view];
        if (consoleTabs) {
          consoleTabs.querySelectorAll("[data-view]").forEach(function (b) {
            b.setAttribute("aria-pressed", String(b.getAttribute("data-view") === view));
          });
        }
      }

      if (available.length === 2 && consoleTabs) {
        consoleTabs.hidden = false;
        consoleTabs.querySelectorAll("[data-view]").forEach(function (b) {
          b.addEventListener("click", function () { show(b.getAttribute("data-view")); });
        });
        show("creator");
      } else {
        show(available[0]);
      }
    });
  }

  /* Pointer-driven 3D tilt for the hero console */
  (function () {
    var el = document.getElementById("ui3d");
    if (!el) return;
    var hero = el.closest(".hero");
    var panel = el.querySelector(".ui3d__panel");
    var reduce = false, fine = false;
    try {
      reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
      fine = window.matchMedia("(pointer: fine)").matches;
    } catch (e) {}

    var baseX = 13, baseY = -13, rangeX = 12, rangeY = 16;
    if (reduce || !fine || !hero || window.innerWidth < 900) {
      el.style.transform = reduce ? "none" : "rotateX(" + baseX + "deg) rotateY(" + baseY + "deg)";
      return;
    }

    var rx = baseX, ry = baseY, tX = baseX, tY = baseY;
    var mx = 50, my = 0, active = false, running = false, raf = 0;

    function loop() {
      rx += (tX - rx) * 0.12;
      ry += (tY - ry) * 0.12;
      el.style.transform = "rotateX(" + rx.toFixed(2) + "deg) rotateY(" + ry.toFixed(2) + "deg)";
      if (panel) {
        panel.style.setProperty("--mx", mx.toFixed(1) + "%");
        panel.style.setProperty("--my", my.toFixed(1) + "%");
      }
      if (!active && Math.abs(rx - tX) < 0.15 && Math.abs(ry - tY) < 0.15) {
        running = false;
        return;
      }
      raf = requestAnimationFrame(loop);
    }
    function start() {
      if (running) return;
      running = true;
      raf = requestAnimationFrame(loop);
    }

    hero.addEventListener("pointermove", function (e) {
      var r = el.getBoundingClientRect();
      if (r.width < 1 || r.height < 1) return;
      var nx = (e.clientX - (r.left + r.width / 2)) / (r.width / 2);
      var ny = (e.clientY - (r.top + r.height / 2)) / (r.height / 2);
      nx = Math.max(-1, Math.min(1, nx));
      ny = Math.max(-1, Math.min(1, ny));
      tY = baseY + nx * rangeY;
      tX = baseX - ny * rangeX;
      mx = ((e.clientX - r.left) / r.width) * 100;
      my = ((e.clientY - r.top) / r.height) * 100;
      active = true;
      start();
    }, { passive: true });

    hero.addEventListener("pointerleave", function () {
      active = false;
      tX = baseX;
      tY = baseY;
      mx = 50;
      my = 0;
      start();
    });
  })();

  /* Scroll reveal (gated by .reveal on <html> so content is never hidden
     when this script fails to load — see the onerror fallback in the pages). */
  (function () {
    var els = Array.prototype.slice.call(document.querySelectorAll("[data-reveal]"));
    if (!els.length) return;
    var rm = false;
    try { rm = window.matchMedia("(prefers-reduced-motion: reduce)").matches; } catch (e) {}
    if (rm || !("IntersectionObserver" in window)) {
      els.forEach(function (el) { el.classList.add("is-visible"); });
      return;
    }
    try {
      var io = new IntersectionObserver(function (entries) {
        entries.forEach(function (en) {
          if (en.isIntersecting) {
            en.target.classList.add("is-visible");
            io.unobserve(en.target);
          }
        });
      }, { threshold: 0.12, rootMargin: "0px 0px -6% 0px" });
      els.forEach(function (el) { io.observe(el); });
    } catch (e) {
      els.forEach(function (el) { el.classList.add("is-visible"); });
    }
  })();

  var year = document.getElementById("year");
  if (year) year.textContent = String(new Date().getFullYear());
})();
