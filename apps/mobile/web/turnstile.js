// Renders Cloudflare's Turnstile widget with the site key in ?k= and hands the result to whoever shows this page:
// the web app (this page in a same-origin frame: postMessage to the parent) or the Android/iOS app (a web view with a
// TurnstileChannel). Messages are {turnstile: "<token>"} or {turnstileError: "<reason>"}.
(function () {
  function deliver(message) {
    var text = JSON.stringify(message);
    if (window.TurnstileChannel && window.TurnstileChannel.postMessage) {
      window.TurnstileChannel.postMessage(text);
    } else if (window.parent && window.parent !== window) {
      window.parent.postMessage(message, window.location.origin);
    }
  }
  window.fourDrawsTurnstileReady = function () {
    var key = new URLSearchParams(window.location.search).get('k');
    if (!key) { deliver({ turnstileError: 'no-site-key' }); return; }
    window.turnstile.render('#w', {
      sitekey: key,
      theme: 'light',
      callback: function (token) { deliver({ turnstile: token }); },
      'error-callback': function (code) { deliver({ turnstileError: String(code || 'error') }); return true; },
      'expired-callback': function () { deliver({ turnstileError: 'expired' }); },
      'timeout-callback': function () { deliver({ turnstileError: 'timeout' }); },
    });
  };
})();
