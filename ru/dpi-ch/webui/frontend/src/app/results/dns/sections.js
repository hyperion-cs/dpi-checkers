import { dnsConfigSkipReason } from '../../reports/reasons.js';
import { compareNames } from '../compare-names.js';
import { checkProgress, checkVerdict, dnsStatusKey, hasIssueStatus, runStatus, stepStateTone } from '../status/status.js';
import { dnsParts } from './parts.js';

const canceledStatus = { Code: 'CANCELED', Reason: 'CANCELED', Msg: 'Canceled' };

export const dnsSections = (steps, reports, runState, { providers, leakTotal = 0, leakCompleted = 0 } = {}) =>
  Object.entries(dnsParts).flatMap(([part, { label, field, pair }]) => {
    const step = steps.find(s => s.kind === 'dns' && s.part === part);
    if (!step) return [];
    const report = reports?.[field];
    const status = report?.Status;
    const issue = hasIssueStatus(status) ? status : undefined;
    const verdict = part === 'leak' ? report?.Verdict : undefined;
    const scheduled = step.providers ?? providers?.[part];
    const totalAttempts = step.attempts ?? leakTotal;
    const canceled = status?.Code === 'CANCELED' || (!step.ready && runState === 'stopped');
    const systemStatuses = part === 'system' ? distinctStatuses(report?.Statuses) : undefined;
    const statuses = part === 'system'
      ? (systemStatuses?.length ? systemStatuses : (canceled ? [canceledStatus] : systemStatuses))
      : undefined;
    const rows = part === 'leak' || part === 'system' ? [] : providerRows(scheduled, report?.Providers, canceled);
    const noProvidersConfigured = part !== 'leak' && part !== 'system' && !rows.length &&
      (scheduled != null || Object.keys(report?.Providers ?? {}).length > 0);
    const busy = !noProvidersConfigured && !step.ready && runState === 'running';
    let progressText;
    if (busy && part === 'leak' && totalAttempts > 0) progressText = `${leakCompleted} of ${totalAttempts} attempts complete...`;
    else if (busy && rows.length) progressText = checkProgress(rows.filter(r => r.statuses?.length).length, rows.length, 'Providers ready', 'providers').text;

    const { state, tone } = noProvidersConfigured && !issue
      ? { state: undefined, tone: undefined }
      : (step.ready ? stepStateTone(step, runState, status?.Code === 'CANCELED', dnsReportHasIssues(report)) : { state: runStatus[runState], tone: undefined });
    return [{ id: part, label, pair, busy, state, tone, report, issue, verdict, rows, statuses, progressText, noProvidersConfigured }];
  });

const dnsReportHasIssues = report => {
  const hasIssue = status => !!status?.Code && status.Code !== 'SKIP' && checkVerdict(status) !== 'Done';
  return hasIssue(report?.Status) ||
    hasIssue(report?.Verdict) ||
    Boolean(report?.Statuses?.some(hasIssue)) ||
    Object.values(report?.Providers ?? {}).some(statuses => statuses?.some(hasIssue));
};

const skippedByConfig = status => status?.Code === 'SKIP' && (!status.Reason || status.Reason === dnsConfigSkipReason);

const distinctStatuses = statuses => {
  const seen = new Set();
  return statuses?.filter(status => {
    const key = dnsStatusKey(status);
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
};

const providerRows = (providers, statuses, canceled) => {
  const results = new Map(Object.entries(statuses ?? {}));
  return [...new Set(providers ?? results.keys())].sort(compareNames)
    .map(name => {
      const items = distinctStatuses(results.get(name));
      return { name, statuses: items?.length ? items : (canceled ? [canceledStatus] : items) };
    })
    .filter(row => !row.statuses?.length || !row.statuses.every(skippedByConfig));
};
