/* Snet website analytics — Baidu Tongji (site id: 5328ab761e2d7bd1e8a51e2d44b5d974) */
(function () {
  "use strict";
  var SITE_ID = "5328ab761e2d7bd1e8a51e2d44b5d974";
  var win = window;
  var hmt = (win._hmt = win._hmt || []);

  // Load Baidu Tongji asynchronously.
  var hm = document.createElement("script");
  hm.async = true;
  hm.src = "https://hm.baidu.com/hm.js?" + SITE_ID;
  var first = document.getElementsByTagName("script")[0];
  if (first && first.parentNode) first.parentNode.insertBefore(hm, first);
  else (document.head || document.documentElement).appendChild(hm);

  function fileName(path) {
    var clean = String(path || "").split("?")[0].split("#")[0];
    var parts = clean.split("/");
    return parts[parts.length - 1] || clean;
  }

  function track(category, action, label) {
    hmt.push(["_trackEvent", category, action, label || ""]);
  }

  // Track downloads, primary CTA buttons and external link clicks.
  document.addEventListener(
    "click",
    function (event) {
      if (!event || !event.target || !event.target.closest) return;
      var link = event.target.closest("a");
      if (!link) return;
      var hrefAttr = link.getAttribute("href") || "";
      if (!hrefAttr) return;

      if (hrefAttr.charAt(0) === "#") {
        if (hrefAttr.slice(1) === "download") {
          track("cta", "download-button", win.location.pathname || "/");
        }
        return;
      }

      var parsed;
      try {
        parsed = new URL(link.href || hrefAttr, win.location.href);
      } catch (e) {
        return;
      }
      if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return;
      var host = (parsed.hostname || "").toLowerCase();
      var pathname = parsed.pathname || "";

      if (host === "dl.snet.ink") {
        track("download", "direct", fileName(pathname));
        return;
      }
      if (host === "github.com" && pathname.indexOf("/releases") !== -1) {
        track("download", "github-release", fileName(pathname) || host);
        return;
      }
      if (host === "snet.ink" || host === "www.snet.ink") {
        return;
      }
      track("outbound", host, fileName(pathname));
    },
    true
  );
})();
