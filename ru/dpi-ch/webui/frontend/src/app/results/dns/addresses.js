import { compareNames } from '../compare-names.js';

export const orderLeakAddresses = items => {
  const byIp = new Map();
  for (const address of items) {
    const ip = address.Ip ?? '';
    const existing = byIp.get(ip);
    if (!existing) {
      byIp.set(ip, { ip, address, key: addressKey(ip) });
      continue;
    }
    const merged = { ...existing.address };
    for (const [field, value] of Object.entries(address)) {
      if (value && !merged[field]) merged[field] = value;
    }
    existing.address = merged;
  }
  return [...byIp.values()].sort((a, b) => {
    if (!a.key || !b.key) return a.key ? -1 : b.key ? 1 : compareNames(a.ip, b.ip);
    const byFamily = a.key.words.length - b.key.words.length;
    if (byFamily) return byFamily;
    for (let i = 0; i < a.key.words.length; i++) {
      if (a.key.words[i] !== b.key.words[i]) return a.key.words[i] - b.key.words[i];
    }
    return compareNames(a.key.zone, b.key.zone);
  }).map(({ address }) => address);
};

const addressKey = value => {
  if (!value.includes(':')) {
    const words = value.split('.').map(Number);
    return words.length === 4 && words.join('.') === value && words.every(w => Number.isInteger(w) && w >= 0 && w <= 255)
      ? { words, zone: '' } : undefined;
  }
  const zoneIndex = value.indexOf('%');
  const address = zoneIndex < 0 ? value : value.slice(0, zoneIndex);
  const zone = zoneIndex < 0 ? '' : value.slice(zoneIndex + 1);
  if (/[^0-9a-f:.]/i.test(address) || (zoneIndex >= 0 && !zone)) return undefined;
  try {
    // The URL parser validates IPv6 and normalizes embedded IPv4 into hex words.
    const canonical = new URL(`http://[${address}]/`).hostname.slice(1, -1);
    const [head, tail] = canonical.split('::');
    const before = head ? head.split(':') : [];
    const after = tail ? tail.split(':') : [];
    const padding = tail === undefined ? [] : Array(8 - before.length - after.length).fill('0');
    return { words: [...before, ...padding, ...after].map(word => Number.parseInt(word, 16)), zone };
  } catch {
    return undefined;
  }
};
