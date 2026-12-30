(function () {
  "use strict";

  var root = document.documentElement;
  var items = Array.prototype.slice.call(document.querySelectorAll("[data-reveal]"));

  function showAll() {
    items.forEach(function (item) {
      item.classList.add("is-visible");
    });
  }

  if (items.length) {
    var reduce = false;
    try {
      reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    } catch (e) {}
    if (reduce || !("IntersectionObserver" in window)) {
      showAll();
    } else {
      try {
        var io = new IntersectionObserver(
          function (entries) {
            entries.forEach(function (entry) {
              if (entry.isIntersecting) {
                entry.target.classList.add("is-visible");
                io.unobserve(entry.target);
              }
            });
          },
          { threshold: 0.1, rootMargin: "0px 0px -5% 0px" }
        );
        items.forEach(function (item) {
          io.observe(item);
        });
      } catch (e) {
        showAll();
      }
    }
  }

  window.requestAnimationFrame(function () {
    root.classList.add("sol-ready");
  });

  document.addEventListener("visibilitychange", function () {
    root.classList.toggle("sol-paused", document.hidden);
  });
})();
