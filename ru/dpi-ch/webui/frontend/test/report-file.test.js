import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import { parseReport, readReportFile } from '../src/app/reports/report-file.js';

test('the same partial report is accepted by the CLI and the browser', async () => {
  const fixture = new URL('../../../checkers/fullcheck/testdata/partial-webhost-report.json', import.meta.url);
  const report = await parseReport(await readFile(fixture, 'utf8'));
  assert.deepEqual(report.Webhost, { 'timed out': { FarmTimeout: true } });
});

test('report field normalization preserves map names and the Webhost IP field', async () => {
  const report = await parseReport(`version: 1
dns:
  plain:
    providers:
      Leak:
        - code: OK
webhost:
  Providers:
    items:
      - ip: 192.0.2.1
        tls:
          san: [example.org]
`);
  assert.deepEqual(report.Dns.Plain.Providers, { Leak: [{ Code: 'OK' }] });
  assert.deepEqual(report.Webhost.Providers.Items, [{ IP: '192.0.2.1', Tls: { San: ['example.org'] } }]);
});

test('invalid field shapes and alias expansion are rejected', async () => {
  await assert.rejects(parseReport('{"Version":1,"Whoami":{"Ip":5}}'), /match the ALL report format/);
  await assert.rejects(parseReport('version: 1\nwhoami: &section {ip: 192.0.2.1}\ndns: *section'), /could not be read/);
});

test('report version must be an integer literal in both JSON and YAML', async () => {
  for (const version of ['1.0', '1e0', '"1"']) {
    await assert.rejects(parseReport(`version: ${version}\nwhoami: {}`), /version must be an integer/);
    await assert.rejects(parseReport(`{"Version":${version},"Whoami":{}}`), /version must be an integer/);
  }
  const report = await parseReport('version: 1\nwhoami: {ttlbms: 12}');
  assert.equal(report.Version, 1);
  assert.equal(report.Whoami.TtlbMs, 12);

  await assert.rejects(parseReport('{"Version":9007199254740993,"Whoami":{}}'), /version is unsupported/);
});

test('report import accepts legacy Alive reasons and rejects files over the size limit', async () => {
  const fixture = { Version: 1, Webhost: { Example: {
    Items: [
      { Alive: { Code: 'ERR', Msg: 'TLS blocked by SNI' } },
      { Alive: { Code: 'ERR', Msg: 'TLS blocked by SNI', Reason: 'CUSTOM_REASON' } },
      { Alive: { Code: 'DNS_PROBLEM', Reason: 'CHECKERS_WEBHOST_ERR_DNS_NO_ADDR', Msg: 'No IPv4 address' } },
    ],
  } } };
  const report = await readReportFile(new File([JSON.stringify(fixture)], 'report.json'));
  assert.equal(report.Webhost.Example.Items[0].Alive.Code, 'DETECTED');
  assert.equal(report.Webhost.Example.Items[0].Alive.Reason, 'CHECKERS_WEBHOST_ERR_BLOCKED_BY_SNI');
  assert.equal(report.Webhost.Example.Items[1].Alive.Code, 'ERR');
  assert.equal(report.Webhost.Example.Items[1].Alive.Reason, 'CUSTOM_REASON');
  assert.equal(report.Webhost.Example.Items[2].Alive.Code, 'DETECTED');

  const oversized = new File([new Uint8Array(16_777_217)], 'report.yaml');
  await assert.rejects(readReportFile(oversized), /up to 16 MiB/);
});

test('report import preserves DNS StatusDto per-endpoint Details', async () => {
  const report = await parseReport(`version: 1
dns:
  plain:
    providers:
      Google DNS:
        - code: PROVIDER_HIJACKING
          reason: CHECKERS_DNS_ERR_PROVIDER_HIJACKING
          msg: Provider hijacking
          details:
            - endpoint: 8.8.8.8:53
              detail: AS12389, Example (198.51.100.1)
`);
  assert.deepEqual(report.Dns.Plain.Providers['Google DNS'][0].Details, [
    { Endpoint: '8.8.8.8:53', Detail: 'AS12389, Example (198.51.100.1)' },
  ]);

  const withLeakVerdict = await parseReport(`version: 1
dns:
  leak:
    status: { code: OK, msg: Ok, reason: NONE }
    verdict:
      code: DETECTED
      reason: CHECKERS_DNS_ERR_LEAK_ISP_RU
      msg: ISP DNS (RU)
      details:
        - endpoint: Exit network
          detail: RU (AS12345; RU Telecom)
    items:
      - ip: 198.51.100.1
`);
  assert.deepEqual(withLeakVerdict.Dns.Leak.Verdict, {
    Code: 'DETECTED',
    Reason: 'CHECKERS_DNS_ERR_LEAK_ISP_RU',
    Msg: 'ISP DNS (RU)',
    Details: [{ Endpoint: 'Exit network', Detail: 'RU (AS12345; RU Telecom)' }],
  });
});

test('report import preserves extended Webhost diagnostics, timings, and TLS metadata', async () => {
  const report = await parseReport(`version: 1
webhost:
  Popular:
    items:
      - group: Example
        ip: 198.51.100.1
        port: 443
        sni: example.com
        tcpms: 11
        tlsms: 18
        httpms: 24
        http:
          proto: HTTP/2.0
          status: 302
          server: nginx
          location: https://notice.invalid/
          altsvc: h3
        tls:
          v: '1.3'
          alpn: h2
          cipher: TLS_AES_128_GCM_SHA256
          issuer: Example CA
          notbefore: '2026-05-01T12:00:00Z'
          notafter: '2027-05-01T12:00:00Z'
          fingerprint: abcdef
          chain: [example.com, Example CA]
          selfsigned: true
          untrusted: true
          hostnamemismatch: true
          hostnameunchecked: true
          cn: example.com
          san: [example.com]
`);
  assert.deepEqual(report.Webhost.Popular.Items, [{
    Group: 'Example',
    IP: '198.51.100.1',
    Port: 443,
    Sni: 'example.com',
    TcpMs: 11,
    TlsMs: 18,
    HttpMs: 24,
    Http: {
      Proto: 'HTTP/2.0',
      Status: 302,
      Server: 'nginx',
      Location: 'https://notice.invalid/',
      AltSvc: 'h3',
    },
    Tls: {
      V: '1.3',
      Alpn: 'h2',
      Cipher: 'TLS_AES_128_GCM_SHA256',
      Issuer: 'Example CA',
      NotBefore: '2026-05-01T12:00:00Z',
      NotAfter: '2027-05-01T12:00:00Z',
      Fingerprint: 'abcdef',
      Chain: ['example.com', 'Example CA'],
      SelfSigned: true,
      Untrusted: true,
      HostnameMismatch: true,
      HostnameUnchecked: true,
      Cn: 'example.com',
      San: ['example.com'],
    },
  }]);
});
