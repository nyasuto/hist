/** @type {import('tailwindcss').Config} */
module.exports = {
  content: ['./web/templates/*.html', './web/static/*.js'],
  darkMode: 'class',
  // JavaScriptから付け外しするクラス
  safelist: ['is-loading'],
};
