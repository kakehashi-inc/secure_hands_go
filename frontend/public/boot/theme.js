// Sets the theme of the page before the first paint, and shows the message for
// browsers that cannot run the web interface. ES5 only: it runs in every
// browser, including the ones that cannot parse the bundle.
(function () {
    'use strict';

    var root = document.documentElement;
    var colors = { light: '#f8fafc', dark: '#0b0f17' };
    var darkQuery = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;

    function meta(name) {
        var el = document.querySelector('meta[name="' + name + '"]');
        return el ? el.getAttribute('content') : null;
    }

    // Pages that follow the OS preference even for a signed-in user: the
    // public pages and the sign-in pages.
    function followsOS() {
        var base = meta('sh-base-path') || '';
        var path = window.location.pathname;
        if (path.indexOf(base + '/') !== 0) {
            return true;
        }
        var rest = path.substring(base.length + 1);
        return /^(s\/|r\/|login|legal)/.test(rest) || rest === 'password/forgot' || rest === 'password/reset';
    }

    var osOnly = followsOS();

    // The theme of the user from <meta name="sh-theme">: "light", "dark" or
    // "auto" (the OS preference).
    function preference() {
        var value = osOnly ? null : meta('sh-theme');
        return value === 'light' || value === 'dark' ? value : 'auto';
    }

    function apply() {
        var theme = preference();
        if (theme === 'auto') {
            theme = darkQuery && darkQuery.matches ? 'dark' : 'light';
        }
        root.setAttribute('data-theme', theme);
        var themeColor = document.querySelector('meta[name="theme-color"]');
        if (themeColor) {
            themeColor.setAttribute('content', colors[theme]);
        }
    }

    apply();
    if (darkQuery) {
        if (darkQuery.addEventListener) {
            darkQuery.addEventListener('change', apply);
        } else if (darkQuery.addListener) {
            darkQuery.addListener(apply);
        }
    }
    // The web interface changes <meta name="sh-theme"> and fires this event
    // when the user's theme becomes known or changes.
    document.addEventListener('sh-theme', apply);

    // The bundle sets data-app as soon as it runs; module scripts run before
    // the load event, so only a browser that cannot run them gets here
    // without it.
    window.addEventListener('load', function () {
        if (!root.hasAttribute('data-app')) {
            var message = document.getElementById('unsupported');
            if (message) {
                message.removeAttribute('hidden');
            }
        }
    });
})();
