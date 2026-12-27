    (function () {
      try {
        var theme = localStorage.getItem('rv_theme');
        if (theme === 'light' || theme === 'ultra') document.documentElement.dataset.theme = theme;
        var color = theme === 'ultra' ? '#000000' : theme === 'light' ? '#eef1f0' : '#0a0d0e';
        var meta = document.querySelector('meta[name="theme-color"]');
        if (meta) meta.setAttribute('content', color);
      } catch (_) {}
    })();
