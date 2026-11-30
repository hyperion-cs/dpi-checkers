import { dnsParts } from '../results/dns/parts.js';

export const reportSteps = data => {
  const steps = [];
  if (data.Whoami) steps.push({ kind: 'whoami' });
  if (data.CidrWhitelist) steps.push({ kind: 'cidr' });
  for (const [part, { field }] of Object.entries(dnsParts)) {
    if (data.Dns?.[field]) steps.push({ kind: 'dns', part });
  }
  for (const group of Object.keys(data.Webhost)) {
    steps.push({ kind: 'webhost', group });
  }
  return steps.map(step => ({ ...step, ready: true }));
};
