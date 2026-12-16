(function () {
  var C = __CONFIG__;
  if (window.__axiomTrack) return;
  window.__axiomTrack = 1;
  var NAME = "_axv", YEAR = 31536000;
  var consent = !C.consent, vid = null, last = null;
  function rnd() {
    var a = new Uint8Array(16), s = "";
    (window.crypto || window.msCrypto).getRandomValues(a);
    for (var i = 0; i < a.length; i++) s += ("0" + a[i].toString(16)).slice(-2);
    return s;
  }
  function cookie() {
    var m = document.cookie.match(/(?:^|;\s*)_axv=([A-Za-z0-9_-]{16,64})/);
    return m ? m[1] : null;
  }
  function keep() {
    vid = cookie() || rnd();
    document.cookie = NAME + "=" + vid + "; max-age=" + YEAR + "; path=/; SameSite=Lax" + (location.protocol === "https:" ? "; Secure" : "");
  }
  function forget() {
    document.cookie = NAME + "=; max-age=0; path=/; SameSite=Lax";
    vid = null;
  }
  function send(ref) {
    if (!consent || !vid) return;
    var body = JSON.stringify({ k: C.k, v: vid, u: location.href, r: ref, t: "view", e: rnd() });
    try {
      if (navigator.sendBeacon && navigator.sendBeacon(C.c, new Blob([body], { type: "text/plain" }))) return;
    } catch (e) {}
    try {
      fetch(C.c, { method: "POST", body: body, mode: "no-cors", keepalive: true, credentials: "omit", headers: { "Content-Type": "text/plain" } });
    } catch (e) {}
  }
  function mark(el, attr) {
    var v = el.getAttribute(attr);
    var join = el.hasAttribute && el.hasAttribute("data-axiom-join") && /^https?:\/\/[^\/]+\/join\//.test(v || "");
    if (!v || (v.indexOf(C.f) !== 0 && !(C.b && v.indexOf(C.b) === 0) && !join) || /[?&]axv=/.test(v)) return;
    el.setAttribute(attr, v + (v.indexOf("?") < 0 ? "?" : "&") + "axv=" + vid + "&axp=" + encodeURIComponent(location.origin + location.pathname));
  }
  function decorate(root) {
    if (!consent || !vid || !C.f || !root.querySelectorAll) return;
    var i, els = root.querySelectorAll("iframe[src],a[href]");
    for (i = 0; i < els.length; i++) mark(els[i], els[i].tagName === "IFRAME" ? "src" : "href");
  }
  function view() {
    var here = location.pathname + location.search;
    if (here === last) return;
    var ref = last === null ? document.referrer : location.origin + last;
    last = here;
    send(ref);
  }
  function start() {
    keep();
    decorate(document);
    view();
  }
  function grant(yes) {
    if (yes === false) {
      consent = false;
      forget();
      return;
    }
    if (consent && vid) return;
    consent = true;
    start();
  }
  var push = history.pushState, replace = history.replaceState;
  history.pushState = function () { var r = push.apply(this, arguments); setTimeout(view, 0); return r; };
  history.replaceState = function () { var r = replace.apply(this, arguments); setTimeout(view, 0); return r; };
  window.addEventListener("popstate", view);
  window.addEventListener("axiom:consent", function (e) { grant(!(e && e.detail === false)); });
  if (window.MutationObserver) {
    new MutationObserver(function (ms) {
      for (var i = 0; i < ms.length; i++) for (var j = 0; j < ms[i].addedNodes.length; j++) {
        var n = ms[i].addedNodes[j];
        if (n.nodeType === 1) { decorate(n.parentNode || n); }
      }
    }).observe(document.documentElement, { childList: true, subtree: true });
  }
  var queued = window.axiom && window.axiom.q;
  window.axiom = function (cmd, val) { if (cmd === "consent") grant(val); };
  if (queued) for (var q = 0; q < queued.length; q++) window.axiom.apply(null, queued[q]);
  if (window.axiomConsent === true) consent = true;
  if (consent) {
    if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", start);
    else start();
  }
})();
