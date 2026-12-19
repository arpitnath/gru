// What Bruno's code expects from its surroundings and QuickJS does not have: URL, timers and random bytes.
// Each is answered by the Go host. This runs before any part is loaded.
(function () {
  var call = globalThis.__host;
  function host(name) {
    return function () {
      var reply = JSON.parse(call(name, JSON.stringify(Array.prototype.slice.call(arguments))));
      if (reply.error) throw new Error(reply.error);
      return reply.value;
    };
  }
  globalThis.global = globalThis;

  // Library code that logs on its own goes nowhere. A script's console is a different object, given to it.
  var silent = function () {};
  globalThis.console = { log: silent, info: silent, warn: silent, error: silent, debug: silent, trace: silent };

  globalThis.crypto = {
    getRandomValues: function (array) {
      var bytes = host('random')(array.length * (array.BYTES_PER_ELEMENT || 1));
      var view = new Uint8Array(array.buffer, array.byteOffset, bytes.length);
      for (var i = 0; i < bytes.length; i++) view[i] = bytes[i];
      return array;
    }
  };

  // A timer waits real time and then runs its callback. There is one thread, so waiting blocks, as it would
  // for a script that awaits the timer anyway.
  globalThis.setTimeout = function (fn, ms) {
    var args = Array.prototype.slice.call(arguments, 2);
    Promise.resolve().then(function () { host('sleep')(Number(ms) || 0); fn.apply(null, args); });
    return 0;
  };
  globalThis.clearTimeout = function () {};

  function URLSearchParams(init) {
    this.pairs = [];
    var text = String(init || '').replace(/^\?/, '');
    if (text) {
      text.split('&').forEach(function (part) {
        var at = part.indexOf('=');
        var name = at < 0 ? part : part.slice(0, at), value = at < 0 ? '' : part.slice(at + 1);
        this.pairs.push([decodeURIComponent(name.replace(/\+/g, ' ')), decodeURIComponent(value.replace(/\+/g, ' '))]);
      }, this);
    }
  }
  URLSearchParams.prototype = {
    get: function (name) { var hit = this.pairs.find(function (p) { return p[0] === name; }); return hit ? hit[1] : null; },
    getAll: function (name) { return this.pairs.filter(function (p) { return p[0] === name; }).map(function (p) { return p[1]; }); },
    has: function (name) { return this.pairs.some(function (p) { return p[0] === name; }); },
    append: function (name, value) { this.pairs.push([String(name), String(value)]); },
    set: function (name, value) { this.delete(name); this.append(name, value); },
    delete: function (name) { this.pairs = this.pairs.filter(function (p) { return p[0] !== name; }); },
    forEach: function (fn, self) { this.pairs.forEach(function (p) { fn.call(self, p[1], p[0], this); }, this); },
    entries: function () { return this.pairs.slice()[Symbol.iterator](); },
    keys: function () { return this.pairs.map(function (p) { return p[0]; })[Symbol.iterator](); },
    values: function () { return this.pairs.map(function (p) { return p[1]; })[Symbol.iterator](); },
    toString: function () {
      return this.pairs.map(function (p) { return encodeURIComponent(p[0]) + '=' + encodeURIComponent(p[1]); }).join('&');
    }
  };
  URLSearchParams.prototype[Symbol.iterator] = URLSearchParams.prototype.entries;

  function URL(input, base) {
    var parts;
    try { parts = host('url')(String(input), base === undefined ? '' : String(base)); }
    catch (e) { throw new TypeError('Invalid URL: ' + input); }
    Object.assign(this, parts);
    this.searchParams = new URLSearchParams(parts.search);
  }
  URL.prototype.toString = function () { return this.href; };
  URL.prototype.toJSON = function () { return this.href; };
  globalThis.URL = URL;
  globalThis.URLSearchParams = URLSearchParams;
})();
