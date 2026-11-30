import { addressFields } from './address-fields.js';
import { dnsSections } from './dns/sections.js';
import { checkProgress, checkVerdict, hasIssueStatus, resultSummary, runStatus } from './status/status.js';
import { webhostGroups } from './webhost/groups.js';

const titles = {
  whoami: 'Who am I?',
  cidr: 'Am I under the CIDR whitelist?',
  dns: 'DNS',
  webhost: 'Webhost',
};

export const runPresentation = (run, checks) => {
  if (!run) return;
  const { data, kind, status, steps = [] } = run;
  const running = status === 'running';
  const whoami = data?.Whoami;
  const whoamiStatus = whoami?.Status;
  const whoamiVerdict = checkVerdict(whoamiStatus);
  const whoamiIssue = hasIssueStatus(whoamiStatus) ? whoamiStatus : undefined;
  const cidr = data?.CidrWhitelist;
  const dns = dnsSections(steps, data?.Dns, status, { leakCompleted: run.dns_leak_attempts_completed });
  const groups = webhostGroups(steps, data?.Webhost, status);
  const currentState = runStatus[status];

  const outcomes = {
    whoami: { verdict: whoamiVerdict, available: !!whoami },
    cidr: { verdict: checkVerdict(cidr?.Status), available: !!cidr },
    dns: { verdict: aggregateVerdict(dns), tone: aggregateTone(dns), available: !!data?.Dns },
    webhost: { verdict: aggregateVerdict(groups), tone: aggregateTone(groups), available: groups.length > 0 },
  };
  const results = Object.entries(outcomes).flatMap(([itemKind, { verdict, tone, available }]) => {
    const sectionSteps = steps.filter(step => step.kind === itemKind);
    if (!sectionSteps.length) return [];
    const ready = sectionSteps.every(step => step.ready);
    const title = checks.find(check => check.id === itemKind)?.title ?? titles[itemKind];
    const issue = kind === 'all' && itemKind === 'whoami' ? whoamiIssue : undefined;
    return [{
      kind: itemKind, title, available, busy: running && !ready,
      state: ready ? verdict : currentState,
      tone: ready ? tone : undefined,
      ...(issue ? { issue } : {}),
    }];
  });

  const progress = kind === 'webhost' ? groups[0]?.progress
    : (kind !== 'cidr' && kind !== 'whoami' ? checkProgress(steps.filter(step => step.ready).length, steps.length, 'Checks ready') : undefined);
  const progressText = running && progress?.total ? progress.text : undefined;
  const summary = resultSummary(status === 'done' && kind === 'whoami' ? whoamiVerdict : currentState, status === 'done' ? outcomes[kind]?.tone : undefined);
  const whoamiRows = whoami ? [...addressFields(whoami), { label: 'TTLB', value: whoami.TtlbMs == null ? undefined : `${whoami.TtlbMs} ms` }] : [];
  return {
    results, running, progress, progressText, summary,
    statusText: run.imported ? 'Imported' : progressText ?? summary.label,
    whoamiRows, cidrStatus: cidr?.Status, dns, groups,
    headerIssue: kind === 'whoami' ? whoamiIssue : kind === 'webhost' ? groups[0]?.issue : undefined,
    headerCheck: kind === 'whoami' ? titles.whoami : run.title,
  };
};

const aggregateTone = sections => sections.some(section => section.tone === 'warning') ? 'warning' : undefined;

const aggregateVerdict = sections => {
  const active = sections.filter(section => section.state);
  return active.length > 0 && active.every(section => section.state === 'Canceled') ? 'Canceled' : 'Done';
};
