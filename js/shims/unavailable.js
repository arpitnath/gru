// Stands in for a module that needs Node or a second engine. Anything that reaches for it fails by name.
module.exports = new Proxy(function () {}, {
  get: (_, name) => {
    if (name === '__esModule') return false;
    return () => { throw new Error('gru: this feature is not supported yet (' + String(name) + ')'); };
  }
});
