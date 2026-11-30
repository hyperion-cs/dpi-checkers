import assert from 'node:assert/strict';
import test from 'node:test';
import { parseReport } from '../src/app/reports/report-file.js';
import { reportSteps } from '../src/app/reports/report-steps.js';
import { dnsSections } from '../src/app/results/dns/sections.js';
import { runPresentation } from '../src/app/results/run-presentation.js';
import { dnsConfigSkipReason } from '../src/app/reports/reasons.js';
import { webhostGroups } from '../src/app/results/webhost/groups.js';

test('live and imported DNS results share section order and warning rules', () => {
  const dns = {
    Doh: { Providers: { A: [{ Code: 'SKIP' }] } },
    Plain: { Providers: { B: [{ Code: 'PROVIDER_TIMEOUT' }] } },
    Leak: { Status: { Code: 'OK' } },
  };
  const imported = reportSteps({ Dns: dns, Webhost: {} });
  const snapshot = imported.toReversed().map(step =>
    step.part === 'plain' ? { ...step, state: 'timeout' } : step);
  const finished = dnsSections(imported, dns, 'done');
  assert.deepEqual(dnsSections(snapshot, dns, 'done'), finished);
  assert.deepEqual(finished.map(({ id, state, tone }) => [id, state, tone]), [
    ['leak', 'Done', undefined], ['plain', 'Done', 'warning'], ['doh', undefined, undefined],
  ]);
  assert.equal(finished[2].noProvidersConfigured, true);
  assert.deepEqual(finished[2].rows, []);
  const [pending] = dnsSections([{ kind: 'dns', part: 'plain', ready: false }], dns, 'running');
  assert.equal(pending.busy, true);
  assert.equal(pending.report, dns.Plain);
  assert.equal(pending.tone, undefined);
});

test('DNS rows collapse duplicate statuses in live and imported results', async () => {
  const verdicts = [
    'PROVIDER_HIJACKING', 'RESPONSE_SPOOFING', 'NXDOMAIN_SPOOFING', 'BOOTSTRAP_SPOOFING', 'EMPTY_BOOTSTRAP',
    'INVALID_HTTPS_CERT', 'NON_2XX_RESP', 'IP_METADATA_UNAVAILABLE', 'PROVIDER_TIMEOUT', 'DNS_PROBLEM', 'LOOKUP_ERR', 'INTERNAL_ERR',
  ].map(Code => ({ Code }));
  const read = { Code: 'INETUTIL_ERR', Reason: 'INETUTIL_ERR_TCP_READ_TIMEOUT', Msg: 'TCP read timeout' };
  const write = { Code: 'INETUTIL_ERR', Reason: 'INETUTIL_ERR_TCP_WRITE_TIMEOUT', Msg: 'TCP write timeout' };
  const reset = { Code: 'INETUTIL_ERR', Reason: 'INETUTIL_ERR_TCP_CONN_RESET', Msg: 'TCP connection reset' };
  const local = { Code: 'ERR', Reason: 'INETUTIL_ERR_LOCAL_INTERFACE', Msg: 'Invalid source address' };
  const unknown = [{ Code: 'ERR', Reason: 'UNKNOWN', Msg: 'First failure' }, { Code: 'ERR', Reason: 'UNKNOWN', Msg: 'Second failure' }];
  const expected = [...verdicts, read, write, reset, local, ...unknown];
  const duplicates = [
    ...verdicts.map(status => ({ ...status, Msg: 'Message from another probe' })),
    { ...read, Msg: 'Another read timed out' }, { ...write }, { ...reset, Msg: 'Another reset' },
    { ...local, Msg: 'Source address unavailable' }, { ...unknown[0] },
  ];
  const provider = { Providers: { Example: [...expected, ...duplicates], Other: [verdicts[2], verdicts[2]] } };
  const live = { Dns: { Plain: provider, Doh: provider }, Whoami: { Status: { Code: 'OK' } }, Webhost: {} };
  const imported = await parseReport(JSON.stringify({ Version: 1, ...live }));
  for (const run of [
    { kind: 'dns', status: 'running', data: live },
    { kind: 'all', status: 'running', data: live },
    { kind: 'all', status: 'done', data: imported, fileName: 'saved.json' },
  ]) {
    const steps = reportSteps(run.data).filter(step => run.kind === 'all' || step.kind === 'dns');
    const checking = run.status === 'running';
    const view = runPresentation({
      ...run, steps: checking ? steps.map(step => ({ ...step, ready: step.kind !== 'dns' })) : steps,
    }, []);
    assert.deepEqual(view.dns.map(({ id, rows }) => [id, rows]), [
      ['plain', [{ name: 'Example', statuses: expected }, { name: 'Other', statuses: [verdicts[2]] }]],
      ['doh', [{ name: 'Example', statuses: expected }, { name: 'Other', statuses: [verdicts[2]] }]],
    ], `${run.kind} ${run.fileName ?? run.status}`);
  }
});

test('DNS providers and leak attempts are visible before any results', () => {
  const steps = [
    { kind: 'dns', part: 'leak', attempts: 3 },
    { kind: 'dns', part: 'plain', providers: ['B', 'A'] },
    { kind: 'dns', part: 'doh', providers: ['C'] },
  ];
  const run = { status: 'running', steps };
  for (const kind of ['dns', 'all']) {
    const first = runPresentation({ ...run, kind }, []);
    assert.equal(first.statusText, '0 of 3 ready...');
    assert.deepEqual(first.dns.map(part => part.progressText), [
      '0 of 3 attempts complete...', '0 of 2 providers ready...', '0 of 1 providers ready...',
    ]);
    assert.deepEqual(first.dns[1].rows.map(row => row.name), ['A', 'B']);
    assert.deepEqual(first.dns[2].rows.map(row => row.name), ['C']);

    const partial = runPresentation({
      ...run, kind, dns_leak_attempts_completed: 2,
      data: { Dns: {
        Leak: { Items: [] },
        Plain: { Providers: { B: [{ Code: 'PROVIDER_TIMEOUT' }], C: [{ Code: 'SKIP', Reason: dnsConfigSkipReason }] } },
        Doh: { Providers: { C: [{ Code: 'INTERNAL_ERR' }] } },
      } },
    }, []);
    assert.deepEqual(partial.dns.map(part => part.progressText), [
      '2 of 3 attempts complete...', '1 of 2 providers ready...', '1 of 1 providers ready...',
    ]);
    assert.deepEqual(partial.dns[0].report.Items, []);
    assert.deepEqual(partial.dns[1].rows.map(row => row.name), ['A', 'B']);
  }
});

test('ALL shows DNS progress until its final summary is ready', () => {
  const data = { Dns: { Plain: { Providers: { Example: [{ Code: 'PROVIDER_TIMEOUT' }] } } } };
  const run = { kind: 'all', status: 'running', data, steps: [
    { kind: 'dns', part: 'plain', ready: true },
    { kind: 'dns', part: 'doh', ready: false },
  ] };
  const [checking] = runPresentation(run, []).results;
  assert.equal(checking.busy, true);
  assert.equal(checking.state, 'Checking...');
  assert.equal(checking.tone, undefined);

  run.steps[1].ready = true;
  const [done] = runPresentation(run, []).results;
  assert.equal(done.busy, false);
  assert.equal(done.state, 'Done');
  assert.equal(done.tone, 'warning');
});

test('DNS omits protocols without scheduled providers and filters skips in imported reports', () => {
  const steps = [{ kind: 'dns', part: 'doh' }];
  const [empty] = dnsSections(steps, undefined, 'running', { providers: { doh: [] } });
  assert.equal(empty.noProvidersConfigured, true);
  assert.equal(empty.busy, false);
  assert.equal(empty.progressText, undefined);

  const skip = { Code: 'SKIP', Reason: dnsConfigSkipReason };
  const Dns = { Doh: { Providers: {
    Skipped: [skip],
    Legacy: [{ Code: 'SKIP' }],
    Failed: [{ Code: 'PROVIDER_TIMEOUT' }],
    Mixed: [{ Code: 'OK' }, skip],
    OtherSkip: [skip, { Code: 'SKIP', Reason: 'OTHER_REASON' }],
  } } };
  const [file] = dnsSections(reportSteps({ Dns, Webhost: {} }), Dns, 'done');
  assert.deepEqual(file.rows.map(row => row.name), ['Failed', 'Mixed', 'OtherSkip']);
  assert.equal(file.tone, 'warning');
});

test('single-result checks do not show a redundant count', () => {
  for (const kind of ['whoami', 'cidr']) {
    const view = runPresentation({ kind, status: 'running', steps: [{ kind }] }, []);
    assert.equal(view.progress, undefined);
    assert.equal(view.statusText, 'Checking...');
  }
});

test('host discovery counts restrictions at the Alive stage', () => {
  const blocked = { Group: 'B', Alive: { Code: 'DETECTED', Reason: 'CHECKERS_WEBHOST_ERR_BLOCKED_BY_SNI' } };
  const reports = { G: { Items: [blocked] } };
  const steps = [
    { kind: 'webhost', group: 'G', hosts_found: 3, discovery_done: true },
    { kind: 'webhost', group: 'H' },
  ];
  const [group, waiting] = webhostGroups(steps, reports, 'running');
  assert.equal(group.busy, true);
  assert.equal(group.progress.total, 3);
  assert.equal(group.progress.ready, 1);
  assert.deepEqual(group.counts, { detected: 1, incomplete: 0, ok: 0 });
  assert.equal(waiting.available, false);
  assert.equal(group.tone, undefined);

  const timedOut = { G: { ...reports.G, FarmTimeout: true } };
  const imported = webhostGroups(reportSteps({ Webhost: timedOut }), timedOut, 'done');
  const live = webhostGroups([{ kind: 'webhost', group: 'G', ready: true, state: 'timeout' }], timedOut, 'done');
  assert.deepEqual(imported, live);
  assert.equal(imported[0].state, 'Done');
  assert.equal(imported[0].tone, 'warning');
});

test('Webhost group and parent summaries use done with warnings in live and imported ALL', () => {
  const ok = { Code: 'OK' };
  const cleanHost = { Alive: ok, Tcp1620: ok, Siberian: ok };
  const data = { Webhost: {
    Clean: { Items: [cleanHost] },
    Restricted: { Items: [{ ...cleanHost, Tcp1620: { Code: 'DETECTED' } }] },
    Possible: { Items: [{ ...cleanHost, Tcp1620: { Code: 'NOT_SUPPORTED_BY_HOST' } }] },
    TimedOut: { FarmTimeout: true },
  } };
  const steps = reportSteps(data);
  const run = { kind: 'all', status: 'done', data, steps };
  const live = runPresentation(run, []);
  const imported = runPresentation({ ...run, imported: true, fileName: 'report.json' }, []);
  assert.equal(imported.statusText, 'Imported');
  assert.equal(live.statusText, 'Done');
  assert.deepEqual(live.results, imported.results);
  assert.deepEqual(live.groups, imported.groups);
  assert.equal(live.results[0].state, 'Done');
  assert.equal(live.results[0].tone, 'warning');
  assert.deepEqual(live.groups.map(({ name, state, tone }) => [name, state, tone]), [
    ['Clean', 'Done', undefined],
    ['Possible', 'Done', 'warning'],
    ['Restricted', 'Done', 'warning'],
    ['TimedOut', 'Done', 'warning'],
  ]);
  assert.equal(live.groups.find(group => group.name === 'Restricted').rows[0].outcome, 'detected');

  const pending = runPresentation({ ...run, status: 'running', steps: steps.map(step =>
    step.group === 'Clean' ? { ...step, ready: false } : step) }, []);
  assert.equal(pending.results[0].state, 'Checking...');
  assert.equal(pending.results[0].tone, undefined);

  const standalone = runPresentation({ ...run, kind: 'webhost', steps: [
    { kind: 'webhost', group: 'Clean', ready: true, state: 'error' },
  ] }, []);
  assert.deepEqual(standalone.summary, { label: 'Done', tone: 'warning' });
});

test('DNS Leak errors produce a warning summary with the original issue available', () => {
  const issue = { Code: 'ERR', Msg: 'Leak attempt failed' };
  const data = { Dns: { Leak: { Status: issue } }, Webhost: {} };
  const steps = reportSteps(data);
  const run = { kind: 'all', status: 'done', data, steps, fileName: 'report.json' };
  const view = runPresentation(run, []);
  assert.equal(view.results[0].state, 'Done');
  assert.equal(view.results[0].tone, 'warning');
  assert.equal(view.dns[0].state, 'Done');
  assert.equal(view.dns[0].tone, 'warning');
  assert.equal(view.dns[0].issue, issue);

  const standalone = runPresentation({ ...run, kind: 'dns', fileName: undefined }, []);
  assert.deepEqual(standalone.summary, { label: 'Done', tone: 'warning' });
});

test('Webhost waits for planned total and preserves it until discovery ends', () => {
  const step = { kind: 'webhost', group: 'Popular Web Services' };
  const initialStandalone = runPresentation({
    kind: 'webhost', status: 'running', steps: [{ ...step, hosts_planned: 0, hosts_found: 0, discovery_done: false }],
    data: { Webhost: { [step.group]: { Items: [] } } },
  }, []);
  const initialAll = runPresentation({
    kind: 'all', status: 'running', steps: [{ ...step, hosts_planned: 0, hosts_found: 0, discovery_done: false }],
    data: { Webhost: { [step.group]: { Items: [] } } },
  }, []);
  assert.equal(initialStandalone.statusText, 'Checking...');
  assert.equal(initialStandalone.progress.total, 0);
  assert.equal(initialAll.groups[0].progressText, undefined);

  for (const [ready, found, discoveryDone, expectedTotal] of [
    [0, 0, false, 15],
    [3, 12, false, 15],
    [6, 12, true, 12],
  ]) {
    const steps = [{ ...step, hosts_planned: 15, hosts_found: found, discovery_done: discoveryDone }];
    const Items = Array.from({ length: ready }, (_, index) => ({ Group: String(index) }));
    const data = { Webhost: { [step.group]: { Items } } };
    const run = { kind: 'webhost', status: 'running', steps, data };
    const standalone = runPresentation(run, []);
    const all = runPresentation({ ...run, kind: 'all' }, []);
    const expected = `${ready} of ${expectedTotal} hosts ready...`;
    assert.equal(standalone.statusText, expected);
    assert.equal(standalone.progress.total, expectedTotal);
    assert.equal(all.groups[0].progressText, expected);
  }

  const groups = webhostGroups([
    { ...step, hosts_planned: 15, hosts_found: 12, discovery_done: true },
    { ...step, group: 'Other services', hosts_planned: 3, hosts_found: 1 },
  ], {}, 'running');
  assert.deepEqual(groups.map(group => [group.name, group.progress.total]), [
    ['Other services', 3], [step.group, 12],
  ]);
});

test('file and live views use the same DNS issue label and progress policy', () => {
  const data = { Dns: { Plain: { Providers: { Example: [{ Code: 'NXDOMAIN_SPOOFING' }] } } }, Webhost: {} };
  const steps = reportSteps(data);
  const finished = runPresentation({ kind: 'all', status: 'done', data, steps }, []);
  const imported = runPresentation({ kind: 'all', status: 'done', data, steps, imported: true, fileName: 'report.json' }, []);
  assert.deepEqual(finished.results, imported.results);
  assert.equal(finished.results[0].tone, 'warning');
  assert.equal(finished.dns[0].state, 'Done');
  assert.equal(finished.dns[0].tone, 'warning');
  assert.equal(imported.statusText, 'Imported');

  const stopped = runPresentation({ kind: 'dns', status: 'stopped', data, steps }, []);
  assert.deepEqual(stopped.summary, { label: 'Canceled', tone: 'warning' });
  assert.equal(stopped.progressText, undefined);
});

test('canceled DNS run marks unfinished scheduled providers as Canceled', () => {
  const view = runPresentation({
    kind: 'dns',
    status: 'stopped',
    steps: [
      { kind: 'dns', part: 'plain', providers: ['Pending', 'Finished'], ready: false },
    ],
    data: {
      Dns: { Plain: { Providers: { Finished: [{ Code: 'OK' }] } } },
    },
  }, []);
  const plain = view.dns[0];
  assert.equal(plain.state, 'Canceled');
  assert.deepEqual(plain.rows, [
    { name: 'Finished', statuses: [{ Code: 'OK' }] },
    { name: 'Pending', statuses: [{ Code: 'CANCELED', Reason: 'CANCELED', Msg: 'Canceled' }] },
  ]);
});

test('resolver addresses use the same numeric and Unicode ordering as the TUI', async () => {
  const { orderLeakAddresses } = await import('../src/app/results/dns/addresses.js');
  const { compareNames } = await import('../src/app/results/compare-names.js');
  const input = ['2001:db8::3%z', '192.0.2.10', '2001:db8::3%a', 'invalid', '192.0.2.2', '192.0.2.2'];
  assert.deepEqual(orderLeakAddresses(input.map(Ip => ({ Ip }))).map(row => row.Ip), [
    '192.0.2.2', '192.0.2.10', '2001:db8::3%a', '2001:db8::3%z', 'invalid',
  ]);
  assert.deepEqual(['😀', 'Z', 'Ａ', 'Æ'].sort(compareNames), ['Z', 'Æ', 'Ａ', '😀']);
});

test('Webhost live and imported groups share order and retain a section error with no hosts', async () => {
  const status = { Code: 'IP_METADATA_UNAVAILABLE', Reason: 'INETLOOKUP_ERR_UNAVAILABLE' };
  const data = await parseReport(JSON.stringify({ Version: 1, Webhost: {
    Zulu: { Items: [] },
    Alpha: { Status: status },
  } }));
  const steps = reportSteps(data);
  const live = webhostGroups(steps.map(step =>
    step.group === 'Alpha' ? { ...step, state: 'error' } : step), data.Webhost, 'done');
  const imported = webhostGroups(steps.toReversed(), data.Webhost, 'done');
  assert.deepEqual(live, imported);
  assert.deepEqual(imported.map(group => [group.name, group.tone]), [['Alpha', 'warning'], ['Zulu', undefined]]);
  assert.deepEqual(imported[0].issue, status);
});

test('YAML reports preserve resolver and Webhost IP kinds', async () => {
  const data = await parseReport([
    'version: 1',
    'dns:',
    '  leak:',
    '    items: [{ip: "fe80::1", ipkind: link-local}]',
    'webhost:',
    '  Local:',
    '    items: [{ip: "127.0.0.1", ipkind: loopback}]',
  ].join('\n'));
  assert.equal(data.Dns.Leak.Items[0].IpKind, 'link-local');
  assert.equal(data.Webhost.Local.Items[0].IpKind, 'loopback');
});

test('orderLeakAddresses merges missing metadata across duplicate resolver entries', async () => {
  const { orderLeakAddresses } = await import('../src/app/results/dns/addresses.js');
  const merged = orderLeakAddresses([
    { Ip: '1.1.1.1', Asn: '' },
    { Ip: '1.1.1.1', Asn: 'AS13335', Org: 'Cloudflare', Location: 'US' },
  ]);
  assert.deepEqual(merged, [{ Ip: '1.1.1.1', Asn: 'AS13335', Org: 'Cloudflare', Location: 'US' }]);
});

test('DNS System section orders above Leak and handles live, imported, and canceled states', async () => {
  const systemSpoof = {
    Code: 'RESPONSE_SPOOFING',
    Reason: 'CHECKERS_DNS_ERR_RESOLVE_SPOOFING',
    Msg: 'Response spoofing',
    Details: [{ Endpoint: 'system', Detail: 'www.instagram.com -> 127.0.0.2 (loopback)' }],
  };
  const data = await parseReport(JSON.stringify({
    Version: 1,
    Dns: {
      System: { Status: { Code: 'OK' }, Statuses: [systemSpoof] },
      Leak: { Status: { Code: 'OK' }, Items: [] },
    },
    Webhost: {},
  }));
  const steps = reportSteps(data);
  assert.deepEqual(steps.map(s => `${s.kind}:${s.part}`), ['dns:system', 'dns:leak']);
  const sections = dnsSections(steps, data.Dns, 'done');
  assert.deepEqual(sections.map(s => s.id), ['system', 'leak']);
  assert.deepEqual(sections[0].statuses, [systemSpoof]);
  assert.equal(sections[0].tone, 'warning');

  const canceled = dnsSections([{ kind: 'dns', part: 'system', ready: false }], undefined, 'stopped');
  assert.equal(canceled[0].statuses[0]?.Code, 'CANCELED');

  const leakSteps = [
    { kind: 'dns', part: 'leak', ready: true },
  ];
  const leakOk = dnsSections(leakSteps, {
    Leak: { Status: { Code: 'OK' }, Verdict: { Code: 'OK', Reason: 'CHECKERS_DNS_ERR_LEAK_NON_RU', Msg: 'Non-RU DNS' } },
  }, 'done');
  assert.equal(leakOk[0].verdict?.Msg, 'Non-RU DNS');
  assert.equal(leakOk[0].tone, undefined);

  const leakWarn = dnsSections(leakSteps, {
    Leak: { Status: { Code: 'OK' }, Verdict: { Code: 'WARNING', Reason: 'CHECKERS_DNS_ERR_LEAK_RU', Msg: 'RU DNS' } },
  }, 'done');
  assert.equal(leakWarn[0].verdict?.Msg, 'RU DNS');
  assert.equal(leakWarn[0].tone, 'warning');
});
