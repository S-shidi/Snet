(function () {
  "use strict";

  var ZH = "zh";
  var EN = "en";
  var currentLang = ZH;

  function applyLang(lang) {
    lang = lang === EN ? EN : ZH;
    currentLang = lang;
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
  var initial =
    saved || (navLang.indexOf("zh") === 0 ? ZH : navLang.indexOf("en") === 0 ? EN : ZH);
  applyLang(initial);

  document.querySelectorAll("[data-lang-btn]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      applyLang(btn.getAttribute("data-lang-btn"));
    });
  });

  /* Platform detection */
  var ua = navigator.userAgent || "";
  var isIOS =
    /iPad|iPhone|iPod/.test(ua) || (/Macintosh/.test(ua) && "ontouchend" in document);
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
      var badge = card.querySelector(".platform__ribbon");
      if (badge) badge.hidden = false;
    }
  }

  /* Copy buttons for command / code blocks */
  function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text);
    }
    return new Promise(function (resolve, reject) {
      var area = document.createElement("textarea");
      area.value = text;
      area.setAttribute("readonly", "");
      area.style.position = "fixed";
      area.style.opacity = "0";
      document.body.appendChild(area);
      area.select();
      try {
        document.execCommand("copy") ? resolve() : reject(new Error("copy failed"));
      } catch (e) {
        reject(e);
      } finally {
        document.body.removeChild(area);
      }
    });
  }

  document.querySelectorAll("[data-copy]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var wrap = btn.closest(".code-block");
      var code = wrap ? wrap.querySelector("code") : null;
      if (!code) return;
      copyText(code.innerText).then(
        function () {
          btn.setAttribute("data-copied", "true");
          var label = btn.querySelector("[data-zh], [data-en]");
          if (label) label.textContent = currentLang === EN ? "Copied" : "已复制";
          window.setTimeout(function () {
            btn.removeAttribute("data-copied");
            if (label) label.textContent = currentLang === EN ? "Copy" : "复制";
          }, 1600);
        },
        function () {}
      );
    });
  });

  /* Active table-of-contents highlight on the help page */
  (function () {
    var tocLinks = Array.prototype.slice.call(
      document.querySelectorAll('.toc a[href^="#"]')
    );
    if (!tocLinks.length) return;
    var map = {};
    var sections = [];
    tocLinks.forEach(function (link) {
      var id = link.getAttribute("href").slice(1);
      var section = document.getElementById(id);
      if (section) {
        map[id] = link;
        sections.push(section);
      }
    });
    if (!sections.length) return;
    var ticking = false;
    function updateActive() {
      ticking = false;
      var line = window.innerHeight * 0.28;
      var current = sections[0];
      sections.forEach(function (section) {
        if (section.getBoundingClientRect().top <= line) current = section;
      });
      // at the very bottom keep the last section highlighted
      if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 4) {
        current = sections[sections.length - 1];
      }
      tocLinks.forEach(function (link) {
        link.removeAttribute("aria-current");
      });
      var active = map[current.id];
      if (active) active.setAttribute("aria-current", "true");
    }
    function onScroll() {
      if (ticking) return;
      ticking = true;
      window.requestAnimationFrame(updateActive);
    }
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onScroll, { passive: true });
    window.addEventListener("hashchange", function () {
      window.setTimeout(updateActive, 0);
    });
    updateActive();
    window.setTimeout(updateActive, 120);
  })();

  /* Scroll reveal (gated by .reveal on <html> so content is never hidden
     when this script fails to load — see the onerror fallback in the pages). */
  (function () {
    var els = Array.prototype.slice.call(document.querySelectorAll("[data-reveal]"));
    if (!els.length) return;
    var rm = false;
    try {
      rm = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    } catch (e) {}
    if (rm || !("IntersectionObserver" in window)) {
      els.forEach(function (el) {
        el.classList.add("is-visible");
      });
      return;
    }
    try {
      var io = new IntersectionObserver(
        function (entries) {
          entries.forEach(function (en) {
            if (en.isIntersecting) {
              en.target.classList.add("is-visible");
              io.unobserve(en.target);
            }
          });
        },
        { threshold: 0.12, rootMargin: "0px 0px -6% 0px" }
      );
      els.forEach(function (el) {
        io.observe(el);
      });
    } catch (e) {
      els.forEach(function (el) {
        el.classList.add("is-visible");
      });
    }
  })();

  var year = document.getElementById("year");
  if (year) year.textContent = String(new Date().getFullYear());
})();
