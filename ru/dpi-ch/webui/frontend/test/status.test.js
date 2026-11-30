import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import { dnsSections } from '../src/app/results/dns/sections.js';
import { runPresentation } from '../src/app/results/run-presentation.js';
import { checkVerdict, hasIssueStatus, statusPresentation } from '../src/app/results/status/status.js';
import { webhostGroups } from '../src/app/results/webhost/groups.js';
import { hostOutcome } from '../src/app/results/webhost/hosts.js';

test('ERR status displays short error message when present and falls back to Check failed', () => {
  const generic = statusPresentation({ Code: 'ERR' });
  assert.equal(generic.label, 'Check failed');
  assert.equal(generic.tone, 'error');

  const restriction = statusPresentation({ Code: 'ERR', Msg: 'ERR' }, { webhostCheck: 'restriction' });
  assert.equal(restriction.label, 'Check failed');
  assert.equal(restriction.tone, 'warning');

  const tlsWarning = statusPresentation(
    { Code: 'ERR', Reason: 'INETUTIL_ERR_TLS_INVALID_KEY_SHARE', Msg: 'tls: invalid key share' },
    { webhostCheck: 'alive' },
  );
  assert.equal(tlsWarning.label, 'tls: invalid key share');
  assert.equal(tlsWarning.tone, 'warning');

  const inetutilErr = statusPresentation({
    Code: 'INETUTIL_ERR',
    Reason: 'INETUTIL_ERR_TCP_CONN_RESET',
    Msg: 'tcp: connection reset',
  });
  assert.equal(inetutilErr.label, 'tcp: connection reset');
  assert.equal(inetutilErr.tone, 'error');
  assert.match(inetutilErr.details?.explanation ?? '', /censor/i);
});

test('webhostGroups exposes farmTimeout and ignores OK Status objects', () => {
  const groups = webhostGroups(
    [{ kind: 'webhost', group: 'Test', ready: true }],
    { Test: { FarmTimeout: true, Status: { Code: 'OK' } } },
    'done',
  );
  assert.equal(groups.length, 1);
  assert.equal(groups[0].farmTimeout, true);
  assert.equal(groups[0].issue, undefined);
  assert.equal(groups[0].available, true);
  assert.equal(groups[0].tone, 'warning');
});

test('status.js handles every reason constant defined in Go checkers/fullcheck/reasons.go', async () => {
  const reasonsGo = await readFile(new URL('../../../checkers/fullcheck/reasons.go', import.meta.url), 'utf8');
  const goReasons = new Set([...reasonsGo.matchAll(/reason:\s*"([^"]+)"/g)].map(([, code]) => code));
  assert.ok(goReasons.size > 0);
  const reasonsJs = await readFile(new URL('../src/app/reports/reasons.js', import.meta.url), 'utf8');
  const statusJs = await readFile(new URL('../src/app/results/status/status.js', import.meta.url), 'utf8');
  for (const source of [reasonsJs, statusJs]) {
    for (const [, literal] of source.matchAll(/'((?:CHECKERS|INETUTIL_ERR|INETLOOKUP_ERR)_[A-Z0-9_]+)'/g)) {
      if (literal === 'CHECKERS_DNS_ERR_SKIP') continue;
      assert.ok(goReasons.has(literal), `reason ${literal} is missing from Go reasons.go`);
    }
  }
});

test('DoH non-2xx OK status shows check icon and * label with clean dialog details', () => {
  const result = statusPresentation(
    { Code: 'OK', Reason: 'CHECKERS_DNS_ERR_DOH_NON_2XX_RESP' },
    { success: 'Not detected', markSuccess: true },
  );
  assert.equal(result.label, 'Not detected *');
  assert.equal(result.tone, 'alternate');
  assert.equal(result.icon, 'check');
  assert.equal(result.details?.icon, 'warning');
  assert.equal(result.details?.label, 'Not detected');
  assert.equal(result.details?.cause, undefined);
  assert.ok(result.details?.explanation);
});

test('CANCELED status displays Canceled with warning icon and details across checks', () => {
  const status = { Code: 'CANCELED', Reason: 'CANCELED', Msg: 'Canceled' };
  for (const options of [{ webhostCheck: 'alive' }, { webhostCheck: 'restriction' }, {}]) {
    const result = statusPresentation(status, options);
    assert.equal(result.label, 'Canceled');
    assert.equal(result.tone, 'warning');
    assert.equal(result.icon, 'warning');
    assert.deepEqual(result.details, {
      icon: 'warning',
      cause: undefined,
      explanation: 'This check was canceled before it could finish.',
    });
  }
});

test('DETECTED and DNS_PROBLEM Alive statuses display short labels and outcomes', () => {
  const nxdomainStatus = {
    Code: 'DETECTED',
    Reason: 'CHECKERS_WEBHOST_ERR_DNS_NOT_FOUND',
    Msg: 'dns: NXDOMAIN',
    Details: [{ Endpoint: 'www.facebook.com', Detail: 'no such host (NXDOMAIN)' }],
  };
  const nxdomain = statusPresentation(nxdomainStatus, { webhostCheck: 'alive' });
  assert.equal(nxdomain.label, 'dns: NXDOMAIN');
  assert.equal(nxdomain.tone, 'detected');
  assert.equal(nxdomain.icon, 'error');
  assert.equal(nxdomain.details?.icon, 'error');
  assert.equal(nxdomain.details?.cause, undefined);
  assert.equal(nxdomain.details?.explanation, 'The system DNS resolver reported that this host does not exist (NXDOMAIN). If you know this domain exists, DNS responses may be spoofed; run the DNS check to verify.');
  assert.deepEqual(nxdomain.details?.items, ['www.facebook.com => no such host (NXDOMAIN)']);
  assert.equal(hostOutcome({ Alive: nxdomainStatus, Tcp1620: { Code: 'SKIP' }, Siberian: { Code: 'SKIP' } }), 'detected');

  const ipv6OnlyStatus = {
    Code: 'DETECTED',
    Reason: 'CHECKERS_WEBHOST_ERR_DNS_NO_ADDR',
    Msg: 'dns: no IPv4 address',
    Details: [{ Endpoint: 'ipv6.example', Detail: 'IPv6 only' }],
  };
  const webhost = statusPresentation(ipv6OnlyStatus, { webhostCheck: 'alive' });
  assert.equal(webhost.label, 'dns: no IPv4 address');
  assert.equal(webhost.tone, 'detected');
  assert.equal(webhost.icon, 'error');
  assert.equal(webhost.details?.icon, 'error');
  assert.equal(webhost.details?.cause, undefined);
  assert.match(webhost.details?.explanation ?? '', /censor/i);
  assert.deepEqual(webhost.details?.items, ['ipv6.example => IPv6 only']);
  assert.equal(hostOutcome({ Alive: ipv6OnlyStatus, Tcp1620: { Code: 'SKIP' }, Siberian: { Code: 'SKIP' } }), 'detected');

  const tcpConnTimeoutStatus = {
    Code: 'DETECTED',
    Reason: 'INETUTIL_ERR_TCP_CONN_TIMEOUT',
    Msg: 'tcp: connection timeout',
  };
  const tcpConnTimeout = statusPresentation(tcpConnTimeoutStatus, { webhostCheck: 'alive' });
  assert.equal(tcpConnTimeout.label, 'tcp: connection timeout');
  assert.equal(tcpConnTimeout.tone, 'detected');
  assert.equal(tcpConnTimeout.icon, 'error');
  assert.equal(tcpConnTimeout.details?.cause, undefined);
  assert.match(tcpConnTimeout.details?.explanation ?? '', /censor/i);
  assert.doesNotMatch(tcpConnTimeout.details?.explanation ?? '', /tspu/i);
  assert.equal(hostOutcome({ Alive: tcpConnTimeoutStatus, Tcp1620: { Code: 'SKIP' }, Siberian: { Code: 'SKIP' } }), 'detected');

  const tcpTimeout = statusPresentation(
    { Code: 'ERR', Reason: 'INETUTIL_ERR_TCP_READ_TIMEOUT', Msg: 'tcp: read timeout' },
    { webhostCheck: 'restriction' },
  );
  assert.equal(tcpTimeout.details?.cause, undefined);
  assert.match(tcpTimeout.details?.explanation ?? '', /TCP probe/);

  const dnsTimeoutStatus = {
    Code: 'DNS_PROBLEM',
    Reason: 'UNKNOWN',
    Msg: 'i/o timeout',
  };
  const plainDns = statusPresentation(dnsTimeoutStatus);
  assert.equal(plainDns.label, 'DNS problem');
  assert.equal(plainDns.tone, 'error');
  assert.equal(plainDns.icon, 'error');
  assert.equal(plainDns.details?.cause, 'i/o timeout');
  assert.equal(hostOutcome({ Alive: dnsTimeoutStatus, Tcp1620: { Code: 'SKIP' }, Siberian: { Code: 'SKIP' } }), 'incomplete');

  const legacy = statusPresentation({ Code: 'LOOKUP_ERR' });
  assert.equal(legacy.label, 'DNS problem');
  assert.equal(legacy.tone, 'error');
});

test('DNS status formats per-endpoint Details into items without duplicating cause', () => {
  const hijacked = statusPresentation({
    Code: 'PROVIDER_HIJACKING',
    Reason: 'CHECKERS_DNS_ERR_PROVIDER_HIJACKING',
    Msg: 'Provider hijacking',
    Details: [{ Endpoint: '8.8.8.8:53', Detail: '198.51.100.1 (AS12389; Example ISP)' }],
  });
  assert.equal(hijacked.label, 'Provider hijacking');
  assert.equal(hijacked.icon, 'error');
  assert.equal(hijacked.details?.cause, undefined);
  assert.deepEqual(hijacked.details?.items, [
    '8.8.8.8:53 => hijacked by 198.51.100.1 (AS12389; Example ISP)',
  ]);

  const bootstrap = statusPresentation({
    Code: 'BOOTSTRAP_SPOOFING',
    Reason: 'CHECKERS_DNS_ERR_DOH_BOOTSTRAP_SPOOFING',
    Msg: 'Bootstrap spoofing',
    Details: [{ Endpoint: 'dns.google', Detail: '198.51.100.1 (AS12389; Example ISP)' }],
  });
  assert.deepEqual(bootstrap.details?.items, [
    'dns.google => resolved to 198.51.100.1 (AS12389; Example ISP)',
  ]);

  const responseSpoof = statusPresentation({
    Code: 'RESPONSE_SPOOFING',
    Reason: 'CHECKERS_DNS_ERR_RESOLVE_SPOOFING',
    Msg: 'Response spoofing',
    Details: [{ Endpoint: '8.8.8.8:53', Detail: 'example.com -> 198.51.100.1 (AS12389; Example ISP)' }],
  });
  assert.deepEqual(responseSpoof.details?.items, [
    '8.8.8.8:53 => example.com -> 198.51.100.1 (AS12389; Example ISP)',
  ]);

  const nxdomain = statusPresentation({
    Code: 'NXDOMAIN_SPOOFING',
    Reason: 'CHECKERS_DNS_ERR_NXDOMAIN_SPOOFING',
    Msg: 'NXDOMAIN spoofing',
    Details: [{ Endpoint: '8.8.8.8:53', Detail: 'www.youtube.com, www.facebook.com' }],
  });
  assert.deepEqual(nxdomain.details?.items, [
    '8.8.8.8:53 => NXDOMAIN for www.youtube.com, www.facebook.com',
  ]);

  const timeout = statusPresentation({
    Code: 'DNS_PROBLEM',
    Reason: 'UNKNOWN',
    Msg: 'i/o timeout',
    Details: [{ Endpoint: '8.8.4.4:53', Detail: 'i/o timeout' }],
  });
  assert.equal(timeout.details?.cause, 'i/o timeout');
  assert.deepEqual(timeout.details?.items, ['8.8.4.4:53']);

  const mixedDnsProblem = statusPresentation({
    Code: 'DNS_PROBLEM',
    Reason: 'UNKNOWN',
    Msg: 'DNS problem',
    Details: [
      { Endpoint: '8.8.4.4:53', Detail: 'i/o timeout' },
      { Endpoint: '8.8.4.5:53', Detail: 'server misbehaving' },
    ],
  });
  assert.equal(mixedDnsProblem.details?.cause, undefined);
  assert.deepEqual(mixedDnsProblem.details?.items, [
    '8.8.4.4:53 => i/o timeout',
    '8.8.4.5:53 => server misbehaving',
  ]);

  const legacy = statusPresentation({
    Code: 'PROVIDER_HIJACKING',
    Reason: 'CHECKERS_DNS_ERR_PROVIDER_HIJACKING',
    Msg: 'Provider hijacking',
  });
  assert.equal(legacy.details?.cause, undefined);
  assert.equal(legacy.details?.items, undefined);
});

test('Siberian TLS handshake timeout uses parallel timeout note', () => {
  const currentTimeout = statusPresentation({
    Code: 'DETECTED',
    Reason: 'INETUTIL_ERR_TLS_HANDSHAKE_TIMEOUT',
    Msg: 'Detected',
  }, { webhostCheck: 'restriction' });
  assert.equal(currentTimeout.details?.summary, undefined);
  assert.equal(currentTimeout.details?.items, undefined);
  assert.match(currentTimeout.details?.explanation ?? '', /parallel series timed out/);
});

test('statusPresentation explains classified TCP closed and TLS handshake reasons', () => {
  for (const [Reason, Msg, needle] of [
    ['INETUTIL_ERR_TCP_CONN_CLOSED', 'tcp: closed', /unexpectedly \(EOF\)/],
    ['INETUTIL_ERR_TLS_NOT_TLS', 'tls: not tls', /did not look like a TLS handshake/],
    ['INETUTIL_ERR_TLS_NO_ALPN', 'tls: no alpn', /no application protocol/],
    ['INETUTIL_ERR_TLS_UNRECOGNIZED_NAME', 'tls: unrecognized name', /unrecognized_name TLS alert/],
  ]) {
    const out = statusPresentation({ Code: 'DETECTED', Reason, Msg }, { webhostCheck: 'alive' });
    assert.equal(out.label, Msg);
    assert.equal(out.tone, 'detected');
    assert.match(out.details?.explanation ?? '', needle);
  }
});

test('hasIssueStatus distinguishes healthy OK payloads from actual issues', () => {
  assert.equal(hasIssueStatus(undefined), false);
  assert.equal(hasIssueStatus({ Code: 'OK', Msg: 'Ok', Reason: 'NONE' }), false);
  assert.equal(hasIssueStatus({ Code: 'ERR' }), true);
  assert.equal(hasIssueStatus({ Msg: 'custom failure' }), true);
});

test('checkVerdict, webhostGroups, dnsSections, and runPresentation propagate CANCELED on imported reports', () => {
  assert.equal(checkVerdict({ Code: 'CANCELED' }), 'Canceled');

  const groups = webhostGroups(
    [
      { kind: 'webhost', group: 'Healthy', ready: true },
      { kind: 'webhost', group: 'Aborted', ready: true },
    ],
    {
      Healthy: { Status: { Code: 'OK', Msg: 'Ok', Reason: 'NONE' } },
      Aborted: { Status: { Code: 'CANCELED', Reason: 'CANCELED', Msg: 'Canceled' } },
    },
    'done',
  );
  assert.equal(groups[0].name, 'Aborted');
  assert.equal(groups[0].state, 'Canceled');
  assert.equal(groups[0].tone, 'warning');
  assert.equal(groups[1].name, 'Healthy');
  assert.equal(groups[1].issue, undefined);
  assert.equal(groups[1].state, 'Done');

  const sections = dnsSections(
    [{ kind: 'dns', part: 'plain', ready: true }],
    { Plain: { Status: { Code: 'CANCELED', Reason: 'CANCELED', Msg: 'Canceled' } } },
    'done',
  );
  assert.equal(sections[0].state, 'Canceled');
  assert.equal(sections[0].tone, 'warning');
  assert.deepEqual(sections[0].issue, { Code: 'CANCELED', Reason: 'CANCELED', Msg: 'Canceled' });

  const presentation = runPresentation({
    status: 'done',
    kind: 'all',
    imported: true,
    steps: [
      { kind: 'dns', part: 'plain', ready: true },
      { kind: 'webhost', group: 'Aborted', ready: true },
    ],
    data: {
      Dns: { Plain: { Status: { Code: 'CANCELED' } } },
      Webhost: { Aborted: { Status: { Code: 'CANCELED' } } },
    },
  }, []);
  const dnsResult = presentation.results.find(item => item.kind === 'dns');
  const webhostResult = presentation.results.find(item => item.kind === 'webhost');
  assert.equal(dnsResult?.state, 'Canceled');
  assert.equal(dnsResult?.tone, 'warning');
  assert.equal(webhostResult?.state, 'Canceled');
  assert.equal(webhostResult?.tone, 'warning');
});

test('CHECKERS_WEBHOST_ERR_DNS_LOCAL_ADDR is flagged as detected with local IP explanation', () => {
  const presented = statusPresentation({
    Code: 'DETECTED',
    Reason: 'CHECKERS_WEBHOST_ERR_DNS_LOCAL_ADDR',
    Msg: 'dns: local IP',
    Details: [{ Endpoint: 'www.instagram.com', Detail: '127.0.0.2 (loopback)' }],
  }, { webhostCheck: 'alive' });
  assert.equal(presented.label, 'dns: local IP');
  assert.equal(presented.tone, 'detected');
  assert.equal(presented.icon, 'error');
  assert.match(presented.details?.explanation ?? '', /local\/non-public address/i);
  assert.deepEqual(presented.details?.items, ['www.instagram.com => 127.0.0.2 (loopback)']);
});

test('DNS Leak verdicts present all severities cleanly and stay clickable for details', () => {
  for (const [Code, Reason, Msg, wantTone, wantIcon, wantDetailIcon, needle] of [
    ['DETECTED', 'CHECKERS_DNS_ERR_LEAK_POSSIBLE', 'Possible DNS leak', 'detected', 'error', 'error', /Exits outside RU|outside RU/i],
    ['DETECTED', 'CHECKERS_DNS_ERR_LEAK_POSSIBLE_PARTIAL', 'Possible DNS leak (partial)', 'detected', 'error', 'error', /partial DNS leak/i],
    ['DETECTED', 'CHECKERS_DNS_ERR_LEAK_ISP_RU', 'ISP DNS (RU)', 'detected', 'error', 'error', /ISP.*censor/i],
    ['DETECTED', 'CHECKERS_DNS_ERR_LEAK_ISP_RU_MIXED', 'ISP DNS (RU, mixed)', 'detected', 'error', 'error', /ISP.*censor/i],
    ['WARNING', 'CHECKERS_DNS_ERR_LEAK_MIXED', 'Mixed DNS (RU / non-RU)', 'warning', 'warning', 'warning', /split between RU and non-RU/i],
    ['WARNING', 'CHECKERS_DNS_ERR_LEAK_RU', 'RU DNS', 'warning', 'warning', 'warning', /located in RU/i],
    ['OK', 'CHECKERS_DNS_ERR_LEAK_NON_RU', 'Non-RU DNS', 'ok', 'check', 'check', /outside RU/i],
  ]) {
    const out = statusPresentation(
      { Code, Reason, Msg, Details: [{ Endpoint: 'Exit network', Detail: 'DE (AS24940; Hetzner)' }] },
      { markSuccess: true },
    );
    assert.equal(out.label, Msg);
    assert.equal(out.tone, wantTone);
    assert.equal(out.icon, wantIcon);
    assert.equal(out.details?.icon, wantDetailIcon);
    assert.equal(out.details?.cause, undefined);
    assert.match(out.details?.explanation ?? '', needle);
    assert.doesNotMatch(out.details?.explanation ?? '', /tspu/i);
    assert.deepEqual(out.details?.items, ['Exit network => DE (AS24940; Hetzner)']);
  }
});
