// The glue between gru and Bruno's own script code. Bruno's classes do the work: this file builds the objects
// they expect, runs the user's code with them, and reports what changed. All state is in S and goes back to
// Go as JSON through __state.
(function () {
  var B = globalThis.Bruno, chai = B.chai;
  var call = globalThis.__host;
  delete globalThis.__host;
  function host(name) {
    return function () {
      var reply = JSON.parse(call(name, JSON.stringify(Array.prototype.slice.call(arguments))));
      if (reply.error) throw new Error(reply.error);
      return reply.value;
    };
  }

  var S, request, response;

  function show(x) { return typeof x === 'string' ? x : JSON.stringify(B.cleanJson(x)); }
  var con = {};
  ['log', 'info', 'warn', 'error', 'debug'].forEach(function (level) {
    con[level] = function () { S.logs.push(Array.prototype.map.call(arguments, show).join(' ')); };
  });

  function need(name) {
    var libs = globalThis.requireObject || {};
    if (Object.prototype.hasOwnProperty.call(libs, name)) return libs[name];
    if (name === 'chai') return chai;
    throw new Error('gru: require("' + name + '") is not supported yet');
  }

  // Scripts that call bru.sendRequest go out through the host, so the Gate sees them and they are recorded.
  globalThis.__gruHost = {
    sendRequest: async function (config, callback) {
      var options = typeof config === 'string' ? { url: config } : (config || {});
      try {
        var seen = host('send')(String(options.method || 'GET'), String(options.url), { headers: options.headers || {}, body: options.data });
        var data = seen.bodyText;
        try { data = JSON.parse(seen.bodyText); } catch (e) {}
        var res = { status: seen.status, statusText: seen.statusText, headers: seen.headers, data: data };
        if (typeof callback === 'function') { await callback(null, res); }
        return res;
      } catch (e) {
        if (typeof callback === 'function') { await callback(e, null); return; }
        throw e;
      }
    }
  };

  function newBru() {
    return new B.Bru({
      runtime: 'quickjs', envVariables: S.vars.env, runtimeVariables: S.vars.runtime, processEnvVars: S.processEnv,
      collectionPath: S.cwd, collectionVariables: S.vars.collection, folderVariables: S.vars.folder,
      requestVariables: S.vars.request, globalEnvironmentVariables: S.globals, oauth2CredentialVariables: {},
      collectionName: S.collectionName, promptVariables: {}, requestUrl: request.url
    });
  }

  // What is on the global object once gru and its parts are loaded. Anything a script adds beyond this is
  // removed before the next request, so one request's script cannot leave something for the next.
  var kept = null;
  function clearGlobals(partsLoaded) {
    var names = Object.getOwnPropertyNames(globalThis);
    if (kept === null || partsLoaded !== kept.parts) { kept = { names: new Set(names), parts: partsLoaded }; return; }
    names.forEach(function (name) { if (!kept.names.has(name)) delete globalThis[name]; });
  }

  globalThis.__setup = function (ctx) {
    clearGlobals(!!globalThis.requireObject + '/' + !!globalThis.__faker);
    S = ctx; S.results = []; S.logs = []; S.error = null; S.failed = false; S.done = true; S.out = null;
    S.vars.env.__name__ = S.envName;
    // gru has no workspace environments. What a script sets as global lasts for this request only.
    S.globals = {};
    request = {
      url: S.req.url, method: S.req.method, headers: S.req.headers, data: S.req.body, name: S.req.name,
      pathParams: [], tags: [], assertionResults: [],
      collectionVariables: S.vars.collection, folderVariables: S.vars.folder, requestVariables: S.vars.request,
      globalEnvironmentVariables: S.globals, oauth2CredentialVariables: {}
    };
    response = undefined;
  };

  globalThis.__setRes = function (r) {
    var data = r.bodyText;
    try { data = JSON.parse(r.bodyText); } catch (e) {}
    var at = new URL(r.url);
    response = {
      status: r.status, statusText: r.statusText, headers: r.headers, data: data, responseTime: r.responseTime,
      request: { protocol: at.protocol, host: at.host, path: at.pathname + at.search }
    };
  };

  function note(results, kind) {
    results.forEach(function (r) {
      S.results.push({ kind: kind, name: r.description, ok: r.status === 'pass', error: r.error || '' });
    });
  }

  globalThis.__run = function (code) {
    S.error = null; S.done = false;
    var bru = newBru();
    var req = new B.BrunoRequest(request);
    var res = response ? new B.BrunoResponse(response) : undefined;
    var tests = B.createBruTestResultMethods(bru, request.assertionResults, chai);
    var fn;
    try {
      fn = new Function('bru', 'req', 'res', 'test', 'expect', 'assert', 'console', 'require',
        'return (async () => {' + code + '\n})()');
    } catch (e) { S.error = 'syntax: ' + e.message; S.done = true; return; }
    function finish(error) {
      return tests.waitForPendingTests().then(function () { return tests.__brunoTestResults.getResults(); }).then(function (all) {
        note(all, 'test');
        S.next = bru.nextRequest; S.skip = !!bru.skipRequest; S.stop = !!bru.stopExecution;
        if (error) S.error = String(error && error.message || error);
        S.done = true;
      });
    }
    Promise.resolve()
      .then(function () { return fn(bru, req, res, tests.test, chai.expect, chai.assert, con, need); })
      .then(function () { return finish(null); }, finish);
  };

  // Assertions are run by Bruno's own assertion runtime, on its plain JavaScript path.
  globalThis.__assert = function (assertions) {
    var results = new B.AssertRuntime({ runtime: 'nodevm' })
      .runAssertions(assertions, request, response, S.vars.env, S.vars.runtime, S.processEnv);
    results.forEach(function (r) {
      S.results.push({ kind: 'assert', name: (r.lhsExpr + ' ' + r.rhsExpr).trim(), ok: r.status === 'pass', error: r.error || '' });
    });
  };

  // A program is code the agent wrote. It gets run, send, exchange and sleep, which all go through the host,
  // and nothing else.
  globalThis.__program = function (code) {
    S.error = null; S.failed = false; S.done = false; S.out = null;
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
    var fn;
    try {
      fn = new Function('run', 'send', 'exchange', 'sleep', 'expect', 'assert', 'console',
        'return (async () => {' + code + '\n})()');
    } catch (e) { S.error = 'syntax: ' + e.message; S.done = true; return; }
    Promise.resolve()
      .then(function () { return fn(api.run, api.send, api.exchange, api.sleep, chai.expect, chai.assert, con); })
      .then(function (v) { S.out = v === undefined ? null : v; S.done = true; },
        function (e) { S.error = String(e && e.message || e); S.failed = !!(e && e.name === 'AssertionError'); S.done = true; });
  };

  globalThis.__dynamic = function (name) { return JSON.stringify(B.dynamic(name)); };

  globalThis.__state = function () {
    var env = Object.assign({}, S.vars.env);
    delete env.__name__;
    return JSON.stringify({
      req: { name: request.name, method: request.method, url: request.url, headers: request.headers, bodyType: S.req.bodyType,
        body: typeof request.data === 'string' ? request.data : (request.data == null ? '' : JSON.stringify(request.data)) },
      runtime: S.vars.runtime, env: env, results: S.results, logs: S.logs, error: S.error, failed: !!S.failed,
      done: S.done, out: S.out === undefined ? null : S.out, next: S.next || '', skip: !!S.skip, stop: !!S.stop
    });
  };
})();
