// 画面が一瞬明るく光らないよう、表示の前にダークモードかどうかを決める
(() => {
  const system = matchMedia('(prefers-color-scheme: dark)');

  function stored() {
    try {
      return localStorage.getItem('theme');
    } catch {
      return null;
    }
  }

  function apply() {
    const theme = stored();
    const dark = theme ? theme === 'dark' : system.matches;
    document.documentElement.classList.toggle('dark', dark);
    return dark;
  }

  apply();
  system.addEventListener('change', apply);
  addEventListener('storage', apply);

  // システム設定と同じ側に戻したときは記録を消し、またシステム設定に合わせる
  window.toggleTheme = () => {
    const dark = !document.documentElement.classList.contains('dark');
    try {
      if (dark === system.matches) {
        localStorage.removeItem('theme');
      } else {
        localStorage.setItem('theme', dark ? 'dark' : 'light');
      }
      apply();
    } catch {
      document.documentElement.classList.toggle('dark', dark);
    }
  };
})();
