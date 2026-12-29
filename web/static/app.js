(() => {
  const $ = (selector) => document.querySelector(selector);

  // メニューとダークモード
  $('[data-theme-toggle]').addEventListener('click', () => window.toggleTheme());
  const menuButton = $('[data-menu-toggle]');
  menuButton.addEventListener('click', () => {
    const closed = $('#menu').classList.toggle('hidden');
    menuButton.setAttribute('aria-expanded', String(!closed));
  });

  // ダイアログは、外側を押しても閉じる
  for (const dialog of document.querySelectorAll('dialog')) {
    dialog.addEventListener('click', (e) => {
      const r = dialog.getBoundingClientRect();
      const inside = e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
      if (e.target === dialog && !inside) dialog.close();
    });
  }
  const shortcuts = $('#shortcuts');
  $('[data-shortcut-help]').addEventListener('click', () => shortcuts.showModal());

  // 履歴の詳細
  const detail = $('#detail');
  for (const row of document.querySelectorAll('[data-visit]')) {
    row.addEventListener('click', () => {
      const { title, address: url, domain, time } = row.dataset;
      $('#detail-title').textContent = title || '(タイトルなし)';
      $('#detail-domain').textContent = domain;
      $('#detail-time').textContent = time;
      $('#detail-url').textContent = url;
      // 履歴には javascript: などのURLも入りうるので、Webページだけを開けるようにする
      const link = $('#detail-link');
      const isWeb = /^https?:\/\//i.test(url);
      link.hidden = !isWeb;
      link.classList.toggle('hidden', !isWeb);
      if (isWeb) link.href = url;
      else link.removeAttribute('href');
      detail.showModal();
    });
  }

  // 読み込み中の表示
  const loading = (on) => document.documentElement.classList.toggle('is-loading', on);
  addEventListener('pageshow', () => loading(false));
  document.addEventListener('submit', (e) => {
    if (e.target.method !== 'dialog') loading(true);
  });
  document.addEventListener('click', (e) => {
    const link = e.target.closest('a[href]');
    if (!link || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    if (link.target || link.hasAttribute('download')) return;
    loading(true);
  });

  // キーボードショートカット
  const follow = (selector) => $(selector)?.click();
  const keys = {
    '/': () => {
      const search = $('#search');
      if (search) search.select();
      else location.href = '/history#search';
    },
    d: () => follow('#menu a:nth-child(1)'),
    h: () => follow('#menu a:nth-child(2)'),
    s: () => follow('#menu a:nth-child(3)'),
    ArrowLeft: () => follow('a[rel=prev]'),
    ArrowRight: () => follow('a[rel=next]'),
    '?': () => shortcuts.showModal(),
  };
  document.addEventListener('keydown', (e) => {
    if (e.isComposing || e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.target.closest('input, select, textarea') || $('dialog[open]')) return;
    const action = Object.hasOwn(keys, e.key) && keys[e.key];
    if (!action) return;
    e.preventDefault();
    action();
  });
  if (location.hash === '#search') $('#search')?.focus();
})();
