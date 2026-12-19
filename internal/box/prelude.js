// The script side of gru: bru, req, res, test and assertions, on top of Bruno's library bundle.
// All state lives in S (set by __setup) and goes back to Go as JSON through __state.
(function () {
  var chai = requireObject.chai, expect = chai.expect, assert = chai.assert;
  var S, bru, req, res, pending = [];

  // Anything gru has not implemented fails loudly instead of quietly doing nothing.
  function strict(obj, label) {
    return new Proxy(obj, {
      get: function (t, k) {
        if (k in t || typeof k === 'symbol' || k === 'then' || k === 'toJSON') return t[k];
        throw new Error('gru: ' + label + '.' + String(k) + ' is not supported yet');
      }
    });
  }
  function has(o, k) { return Object.prototype.hasOwnProperty.call(o, k); }
  function lookup(k) {
    var order = ['runtime', 'request', 'folder', 'env', 'collection'];
    for (var i = 0; i < order.length; i++) if (has(S.vars[order[i]], k)) return S.vars[order[i]][k];
    if (k.indexOf('process.env.') === 0) return S.processEnv[k.slice(12)];
  }
  function interpolate(s) {
    if (typeof s !== 'string') return s;
    return s.replace(/\{\{([^}]+)\}\}/g, function (m, k) {
      var v = lookup(k.trim());
      return v === undefined ? m : (typeof v === 'object' ? JSON.stringify(v) : String(v));
    });
  }
  function scope(name, cap) {
    var o = {}, v = function () { return S.vars[name]; };
    o['get' + cap] = function (k) { return v()[k]; };
    o['has' + cap] = function (k) { return has(v(), k); };
    o['set' + cap] = function (k, x) { v()[k] = x; };
    o['delete' + cap] = function (k) { delete v()[k]; };
    o['getAll' + cap + 's'] = function () { return Object.assign({}, v()); };
    return o;
  }
  function walk(v, path) {
    String(path).split(/[.\[\]]/).filter(Boolean).forEach(function (seg) { v = v == null ? undefined : v[seg]; });
    return v;
  }
  function show(x) { return typeof x === 'string' ? x : JSON.stringify(x); }
  function headerGet(h, name) { return h[String(name).toLowerCase()]; }

  globalThis.__setup = function (ctx) {
    S = ctx; S.results = []; S.logs = []; S.error = null; S.done = true;
    // Scripts see a JSON body as an object. If they leave it alone, the original text is what gets sent.
    S.bodyRaw = S.req.body;
    if (S.req.bodyType === 'json') { try { S.req.body = JSON.parse(S.req.body); } catch (e) {} }
    S.bodyKey = JSON.stringify(S.req.body);

    bru = strict(Object.assign({},
      scope('runtime', 'Var'), scope('env', 'EnvVar'), scope('collection', 'CollectionVar'),
      {
        getFolderVar: function (k) { return S.vars.folder[k]; },
        getRequestVar: function (k) { return S.vars.request[k]; },
        getProcessEnv: function (k) { return S.processEnv[k]; },
        getEnvName: function () { return S.envName; },
        getCollectionName: function () { return S.collectionName; },
        cwd: function () { return S.cwd; },
        interpolate: interpolate,
        // ponytail: sleep and setTimeout do not really wait; add a host timer if a script depends on the delay
        sleep: function () { return Promise.resolve(); }
      }), 'bru');

    var R = S.req;
    req = strict({
      getUrl: function () { return R.url; }, setUrl: function (u) { R.url = u; },
      getMethod: function () { return R.method; }, setMethod: function (m) { R.method = m; },
      getName: function () { return R.name; },
      getHeaders: function () { return R.headers; }, setHeaders: function (h) { R.headers = h; },
      getHeader: function (n) { return R.headers[n]; }, setHeader: function (n, v) { R.headers[n] = v; },
      deleteHeader: function (n) { delete R.headers[n]; },
      getBody: function () { return R.body; }, setBody: function (b) { R.body = b; },
      get url() { return R.url; }, get method() { return R.method; },
      get headers() { return R.headers; }, get body() { return R.body; }, get name() { return R.name; }
    }, 'req');
    res = undefined;
  };

  globalThis.__setRes = function (r) {
    var body = r.bodyText;
    try { body = JSON.parse(r.bodyText); } catch (e) {}
    var f = function (path) { return walk(f.body, path); };
    f.status = r.status; f.statusText = r.statusText; f.headers = r.headers; f.body = body;
    f.responseTime = r.responseTime; f.url = r.url;
    f.getStatus = function () { return f.status; };
    f.getStatusText = function () { return f.statusText; };
    f.getHeaders = function () { return f.headers; };
    f.getHeader = function (n) { return headerGet(f.headers, n); };
    f.getBody = function () { return f.body; };
    f.getResponseTime = function () { return f.responseTime; };
    f.getUrl = function () { return f.url; };
    f.getSize = function () { return { body: r.size, headers: 0, total: r.size }; };
    res = strict(f, 'res');
  };

  function test(name, fn) {
    var p = (async function () {
      try { await fn(); S.results.push({ kind: 'test', name: name, ok: true }); }
      catch (e) { S.results.push({ kind: 'test', name: name, ok: false, error: String(e && e.message || e) }); }
    })();
    pending.push(p);
    return p;
  }
  var con = {};
  ['log', 'info', 'warn', 'error', 'debug'].forEach(function (m) {
    con[m] = function () { S.logs.push(Array.prototype.map.call(arguments, show).join(' ')); };
  });
  function req_(name) {
    if (has(requireObject, name)) return requireObject[name];
    throw new Error('gru: require("' + name + '") is not supported yet');
  }
  function later(fn) { Promise.resolve().then(fn); return 0; }

  globalThis.__run = function (code) {
    S.error = null; S.done = false; pending = [];
    var fn;
    try {
      fn = new Function('bru', 'req', 'res', 'test', 'expect', 'assert', 'console', 'require', 'setTimeout',
        'return (async () => {' + code + '\n})()');
    } catch (e) { S.error = 'syntax: ' + e.message; S.done = true; return; }
    Promise.resolve()
      .then(function () { return fn(bru, req, res, test, expect, assert, con, req_, later); })
      .then(function () { return Promise.all(pending); })
      .then(function () { S.done = true; }, function (e) { S.error = String(e && e.message || e); S.done = true; });
  };

  // A program is code the agent wrote. It gets run, send, exchange and sleep, which all go through the host,
  // and nothing else. The host function is taken out of reach before the program's code runs.
  globalThis.__program = function (code) {
    S.error = null; S.failed = false; S.done = false; S.out = null; pending = [];
    var call = globalThis.__host;
    delete globalThis.__host;
    function host(name) {
      return function () {
        var reply = JSON.parse(call(name, JSON.stringify(Array.prototype.slice.call(arguments))));
        if (reply.error) throw new Error(reply.error);
        return reply.value;
      };
    }
    function view(x) {
      try { x.body = JSON.parse(x.bodyText); } catch (e) { x.body = x.bodyText; }
      delete x.bodyText;
      return x;
    }
    var api = {
      run: async function (path, variables) { return view(host('run')(String(path), variables || {})); },
      send: async function (method, url, options) { return view(host('send')(String(method), String(url), options || {})); },
      exchange: function (id) { return view(host('exchange')(String(id))); },
      sleep: async function (ms) { host('sleep')(Number(ms) || 0); }
    };
    function timeout(fn, ms) { api.sleep(ms).then(fn); return 0; }
    var fn;
    try {
      fn = new Function('run', 'send', 'exchange', 'sleep', 'expect', 'assert', 'console', 'setTimeout',
        'return (async () => {' + code + '\n})()');
    } catch (e) { S.error = 'syntax: ' + e.message; S.done = true; return; }
    Promise.resolve()
      .then(function () { return fn(api.run, api.send, api.exchange, api.sleep, expect, assert, con, timeout); })
      .then(function (v) { S.out = v === undefined ? null : v; S.done = true; },
        function (e) { S.error = String(e && e.message || e); S.failed = !!(e && e.name === 'AssertionError'); S.done = true; });
  };

  // Right-hand side of an assertion, read the way Bruno reads it.
  function operand(raw) {
    var s = interpolate(String(raw)).trim();
    if (s === 'true') return true; if (s === 'false') return false;
    if (s === 'null') return null; if (s === 'undefined') return undefined;
    if (/^(["']).*\1$/.test(s)) return s.slice(1, -1);
    if (s !== '' && !isNaN(s) && Math.abs(Number(s)) <= Number.MAX_SAFE_INTEGER) return Number(s);
    return s;
  }
  function list(raw) { return String(raw).replace(/^\[|\]$/g, '').split(',').map(operand); }
  var ops = {
    eq: function (l, r) { expect(l).to.equal(operand(r)); }, neq: function (l, r) { expect(l).to.not.equal(operand(r)); },
    gt: function (l, r) { expect(l).to.be.above(operand(r)); }, gte: function (l, r) { expect(l).to.be.at.least(operand(r)); },
    lt: function (l, r) { expect(l).to.be.below(operand(r)); }, lte: function (l, r) { expect(l).to.be.at.most(operand(r)); },
    in: function (l, r) { expect(l).to.be.oneOf(list(r)); }, notIn: function (l, r) { expect(l).to.not.be.oneOf(list(r)); },
    contains: function (l, r) { expect(l).to.include(operand(r)); }, notContains: function (l, r) { expect(l).to.not.include(operand(r)); },
    length: function (l, r) { expect(l).to.have.lengthOf(operand(r)); },
    matches: function (l, r) { expect(l).to.match(new RegExp(interpolate(String(r)))); },
    notMatches: function (l, r) { expect(l).to.not.match(new RegExp(interpolate(String(r)))); },
    startsWith: function (l, r) { expect(String(l).startsWith(operand(r)), 'startsWith').to.equal(true); },
    endsWith: function (l, r) { expect(String(l).endsWith(operand(r)), 'endsWith').to.equal(true); },
    between: function (l, r) { var a = list(r); expect(l).to.be.within(a[0], a[1]); },
    isEmpty: function (l) { expect(l).to.be.empty; }, isNotEmpty: function (l) { expect(l).to.not.be.empty; },
    isNull: function (l) { expect(l).to.be.null; }, isUndefined: function (l) { expect(l).to.be.undefined; },
    isDefined: function (l) { expect(l).to.not.be.undefined; },
    isTruthy: function (l) { expect(!!l).to.equal(true); }, isFalsy: function (l) { expect(!!l).to.equal(false); },
    isJson: function (l) { expect(l !== null && typeof l === 'object').to.equal(true); },
    isNumber: function (l) { expect(l).to.be.a('number'); }, isString: function (l) { expect(l).to.be.a('string'); },
    isBoolean: function (l) { expect(l).to.be.a('boolean'); }, isArray: function (l) { expect(l).to.be.an('array'); }
  };
  globalThis.__assert = function (expr, op, value) {
    var name = (expr + ' ' + op + ' ' + (value == null ? '' : value)).trim(), out = { kind: 'assert', name: name, ok: true };
    try {
      if (!ops[op]) throw new Error('gru: assertion operator "' + op + '" is not supported yet');
      var lhs = new Function('res', 'req', 'bru', 'return (' + expr + ')')(res, req, bru);
      try { ops[op](lhs, value); } catch (e) { out.ok = false; out.error = 'got ' + show(lhs); }
    } catch (e) { out.ok = false; out.error = String(e && e.message || e); }
    S.results.push(out);
  };

  globalThis.__state = function () {
    var r = Object.assign({}, S.req);
    if (JSON.stringify(r.body) === S.bodyKey) r.body = S.bodyRaw;
    else if (typeof r.body !== 'string') r.body = JSON.stringify(r.body);
    return JSON.stringify({
      req: r, runtime: S.vars.runtime, env: S.vars.env,
      results: S.results, logs: S.logs, error: S.error, failed: !!S.failed, done: S.done, out: S.out === undefined ? null : S.out
    });
  };
})();
