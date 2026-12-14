// Sets data-theme before first paint (loaded blocking in <head>).
// No inline script: the CSP forbids it. Toggle logic lives in app.js.
(function () {
  'use strict';
  var theme = null;
  try { theme = localStorage.getItem('theme'); } catch (e) { /* storage blocked */ }
  if (theme !== 'business2' && theme !== 'corporate2') {
    theme = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches
      ? 'business2'
      : 'corporate2';
  }
  document.documentElement.setAttribute('data-theme', theme);
})();
