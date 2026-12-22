    (function () {
      try {
        var theme = localStorage.getItem('rv_theme');
        if (theme === 'dark' || theme === 'ultra') document.documentElement.dataset.theme = theme;
      } catch (_) {}
    })();
