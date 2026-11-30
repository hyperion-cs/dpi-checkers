import { compareNames } from '../compare-names.js';
import { checkProgress, hasIssueStatus, stepStateTone } from '../status/status.js';
import { hostOutcome, hostOutcomes } from './hosts.js';

export const webhostGroups = (steps, reports, runState) => steps
  .filter(step => step.kind === 'webhost')
  .sort((a, b) => compareNames(a.group, b.group))
  .map(step => summarizeGroup(step, Object.hasOwn(reports ?? {}, step.group) ? reports[step.group] : undefined, runState));

const summarizeGroup = (step, report, runState) => {
  const { group: name, ready = false } = step;
  const rows = (report?.Items ?? []).map((host, index) => ({ host, index, outcome: hostOutcome(host) }));
  const counts = Object.fromEntries(hostOutcomes.map(({ tone }) => [tone, 0]));
  for (const { outcome } of rows) counts[outcome]++;

  const status = report?.Status;
  const issue = hasIssueStatus(status) ? status : undefined;
  const farmTimeout = !!report?.FarmTimeout;
  const found = step.hosts_found ?? 0;
  const scheduled = step.discovery_done || ready ? found : Math.max(found, step.hosts_planned ?? 0);
  const total = Math.max(rows.length, scheduled);
  const busy = runState === 'running' && !ready;
  const progress = checkProgress(rows.length, total, 'Hosts ready', 'hosts');
  const { state, tone } = stepStateTone(step, runState, status?.Code === 'CANCELED', issue || farmTimeout || counts.detected > 0 || counts.incomplete > 0);
  return {
    name, rows, counts, state, tone, issue, farmTimeout, busy, progress,
    available: !!report || ready || farmTimeout || !!issue,
    progressText: busy && total ? progress.text : undefined,
  };
};
