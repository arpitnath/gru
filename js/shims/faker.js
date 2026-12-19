// The faker library is loaded as its own part, and only for a request that uses a dynamic variable.
export const faker = new Proxy({}, {
  get: (_, group) => {
    if (!globalThis.__faker) throw new Error('gru: the dynamic-variable part is not loaded');
    return globalThis.__faker[group];
  }
});
