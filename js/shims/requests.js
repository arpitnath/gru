// Bruno's network package needs Node. Scripts reach the network through gru's host instead.
const unsupported = (name) => () => { throw new Error('gru: ' + name + ' is not supported yet'); };
module.exports = {
  scripting: { createSendRequest: () => (...args) => globalThis.__gruHost.sendRequest(...args) },
  cookies: { jar: unsupported('bru.cookies'), getCookiesForUrl: unsupported('bru.cookies') }
};
