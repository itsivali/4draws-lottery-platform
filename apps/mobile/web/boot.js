// Loaded from index.html (a file, not inline, so the Content-Security-Policy can allow scripts from this host only).
// The root address is the landing; every other path is the app. Old /#/… links from before path URLs still open
// the app.
(function () {
  var app = location.pathname !== '/' || location.hash.length > 1;
  if (app) {
    var landing = document.getElementById('landing');
    if (landing) landing.remove();
    var s = document.createElement('script');
    s.src = 'flutter_bootstrap.js';
    s.async = true;
    document.body.appendChild(s);
  }
})();
