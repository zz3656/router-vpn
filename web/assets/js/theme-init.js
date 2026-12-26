    (function () {
      try {
        var theme = localStorage.getItem('rv_theme');
        if (theme === 'dark' || theme === 'ultra') document.documentElement.dataset.theme = theme;
        var color = theme === 'ultra' ? '#000000' : theme === 'dark' ? '#0e1012' : '#f4f2ec';
        var meta = document.querySelector('meta[name="theme-color"]');
        if (meta) meta.setAttribute('content', color);
      } catch (_) {}
    })();
