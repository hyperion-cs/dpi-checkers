import { webhostCheckTone } from '../status/status.js';
import { compareNames } from '../compare-names.js';

export const hostOutcomes = [
  { tone: 'detected', label: 'restricted' },
  { tone: 'incomplete', label: 'possible' },
  { tone: 'ok', label: 'unrestricted' },
];

export const hostChecks = [
  { label: 'Alive', field: 'Alive', kind: 'alive', success: 'Yes' },
  { label: 'Tcp 16-20', field: 'Tcp1620', kind: 'restriction', success: 'No' },
  { label: 'Siberian', field: 'Siberian', kind: 'restriction', success: 'No' },
];

export const hostOutcome = host => {
  let outcome = 'ok';
  for (const { field, kind } of hostChecks) {
    const tone = webhostCheckTone(host[field], kind);
    if (tone === 'detected') return tone;
    if (tone !== 'ok') outcome = 'incomplete';
  }
  return outcome;
};

const rate = new Intl.NumberFormat('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1 });

export const burstText = value => rate.format(value).replaceAll(',', "'");

export const compareHostRows = ({ host: a }, { host: b }) =>
  Number(a.Location === 'RU') - Number(b.Location === 'RU')
  || compareNames(a.Group ?? '', b.Group ?? '');

const certNameLimit = 32;
const certHeadLen = 10;
const sanPreviewBudget = 40;
const sanPreviewMaxItems = 3;

export const truncateCertName = (name, limit = certNameLimit) => {
  const chars = Array.from(name);
  if (chars.length <= limit) return { text: name, truncated: false };
  if (!name.includes(' ') && name.includes('.')) {
    const tail = limit - 3 - certHeadLen;
    return {
      text: `${chars.slice(0, certHeadLen).join('')}...${chars.slice(-tail).join('')}`,
      truncated: true,
    };
  }
  return {
    text: `${chars.slice(0, limit - 3).join('').trimEnd()}...`,
    truncated: true,
  };
};

const parseSanRank = name => {
  const wild = name.startsWith('*.');
  const host = wild ? name.slice(2) : name;
  const dots = (host.match(/\./g) ?? []).length;
  return { noDot: dots === 0 ? 1 : 0, dots, wild: Number(wild), len: Array.from(host).length };
};

const compareSanPreview = (a, b) => {
  const ra = parseSanRank(a);
  const rb = parseSanRank(b);
  return ra.noDot - rb.noDot
    || ra.dots - rb.dots
    || ra.wild - rb.wild
    || ra.len - rb.len
    || compareNames(a, b);
};

export const certificatePreview = tls => {
  const cn = tls?.Cn ? truncateCertName(tls.Cn) : { text: '', truncated: false };
  const sanNames = (tls?.San ?? []).filter(Boolean);
  const sorted = sanNames.slice().sort(compareSanPreview);
  const shown = [];
  for (let i = 0, used = 0; i < sorted.length && shown.length < sanPreviewMaxItems; i++) {
    const item = truncateCertName(sorted[i]);
    const nextLen = Array.from(item.text).length;
    if (i > 0 && used + 2 + nextLen > sanPreviewBudget) break;
    shown.push(item);
    used += (i > 0 ? 2 : 0) + nextLen;
  }
  const hiddenCount = Math.max(0, sanNames.length - shown.length);
  const truncated = cn.truncated || shown.some(item => item.truncated);
  const moreLabel = hiddenCount > 0 ? `+${hiddenCount}` : (truncated ? '...' : '');
  return { cn: cn.text, san: shown.map(item => item.text).join(', '), moreLabel };
};
