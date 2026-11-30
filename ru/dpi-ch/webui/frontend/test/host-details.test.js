import assert from 'node:assert/strict';
import test from 'node:test';
import {
  formatCertValidity,
  formatHostTarget,
  hasHostCertificate,
  hostCertWarningSummary,
  hostCertificateRows,
  hostDetailRows,
  hostTotalTimingMs,
} from '../src/app/results/webhost/host-details.js';

const rowMap = rows => new Map(rows.map(row => [row.label, row]));

test('formatHostTarget handles IPv4, IPv6, and missing ports', () => {
  assert.equal(formatHostTarget({ IP: '198.51.100.1', Port: 443 }), '198.51.100.1:443');
  assert.equal(formatHostTarget({ IP: '2001:db8::1', Port: 8443 }), '[2001:db8::1]:8443');
  assert.equal(formatHostTarget({ IP: '198.51.100.1' }), '198.51.100.1');
  assert.equal(formatHostTarget({}), '');
});

test('hostDetailRows and hostCertificateRows expose extended diagnostic fields', () => {
  const now = new Date('2026-11-29T12:00:00Z');
  const host = {
    Group: 'YouTube',
    IP: '142.250.74.14',
    Port: 443,
    Sni: 'www.youtube.com',
    Org: 'Google LLC',
    AS: 'AS15169',
    Prefix: '142.250.0.0/15',
    Location: 'US',
    Http: { Proto: 'HTTP/2.0', Status: 302, Server: 'ESF', Location: 'https://consent.example/', AltSvc: 'h3' },
    Tls: {
      V: '1.3',
      Alpn: 'h2',
      Cipher: 'TLS_AES_128_GCM_SHA256',
      Issuer: 'WE2 (Google Trust Services)',
      NotBefore: '2026-09-01T00:00:00Z',
      NotAfter: '2026-11-28T00:00:00Z',
      Fingerprint: '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef',
      Chain: ['*.google.com', 'WE2 (Google Trust Services)'],
      SelfSigned: true,
      HostnameMismatch: true,
      Cn: '*.google.com',
      San: ['*.google.com', 'youtube.com'],
    },
    TcpMs: 9,
    TlsMs: 14,
    HttpMs: 28,
    Alive: { Code: 'OK', Reason: 'NONE' },
    Tcp1620: { Code: 'OK', Reason: 'NONE' },
    Siberian: { Code: 'OK', Reason: 'NONE' },
    BurstTxKbps: 1520.5,
    BurstRxKbps: 310.2,
  };

  const detailRows = hostDetailRows(host, now);
  assert.equal(detailRows[0]?.label, 'Group');
  assert.equal(detailRows[0]?.value, 'YouTube');
  const rows = rowMap(detailRows);
  assert.equal(rows.get('Target')?.value, '142.250.74.14:443');
  assert.equal(rows.get('Target')?.kind, 'copyable');
  assert.equal(rows.get('SNI')?.value, 'www.youtube.com');
  assert.equal(rows.get('AS')?.value, 'AS15169');
  assert.equal(rows.get('AS')?.kind, 'copyable');
  assert.equal(rows.get('HTTP')?.value, 'HTTP/2.0 302; ESF; Alt-Svc h3');
  assert.equal(rows.get('Redirect')?.value, 'https://consent.example/');
  assert.equal(rows.get('Redirect')?.kind, undefined);
  assert.equal(rows.get('TLS')?.value, '1.3; h2; TLS_AES_128_GCM_SHA256');
  assert.equal(rows.get('Certificate')?.value, 'Self-signed; hostname mismatch; expired');
  assert.equal(rows.get('Certificate')?.kind, 'status');
  assert.equal(rows.get('Certificate')?.tone, 'warning');
  assert.equal(rows.get('Certificate')?.icon, 'warning');
  assert.equal(rows.has('Issuer'), false);
  assert.equal(rows.has('Period'), false);
  assert.equal(rows.get('Timing')?.value, 'TCP 9 ms; TLS 14 ms; HTTP 28 ms');
  assert.equal(rows.get('Alive')?.value, 'Yes');
  assert.equal(rows.get('Alive')?.kind, 'status');
  assert.equal(rows.get('Alive')?.tone, 'ok');
  assert.equal(rows.get('Alive')?.icon, 'check');
  assert.equal(rows.get('Tcp 16-20')?.kind, 'status');
  assert.equal(rows.get('Tcp 16-20')?.tone, 'ok');
  assert.equal(rows.get('Tcp 16-20')?.icon, 'check');
  assert.equal(rows.get('Siberian')?.kind, 'status');
  assert.equal(rows.get('Siberian')?.tone, 'ok');
  assert.equal(rows.get('Siberian')?.icon, 'check');
  assert.equal(rows.get('Burst')?.value, "Tx 1'520.5 kb/s; Rx 310.2 kb/s");

  assert.equal(hasHostCertificate(host), true);
  assert.deepEqual(hostCertificateRows(host, now), [
    { label: 'Status', value: 'Self-signed; hostname mismatch; expired', kind: 'status', tone: 'warning', icon: 'warning' },
    { label: 'Issuer', value: 'WE2 (Google Trust Services)' },
    { label: 'Period', value: '2026-09-01 .. 2026-11-28', kind: 'status', tone: 'warning', icon: '' },
    {
      label: 'SHA-256',
      value: '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef',
      display: '0123456',
      kind: 'copyable',
    },
    { label: 'CN', value: '*.google.com' },
    { label: 'Chain #2', value: '*.google.com' },
    { label: 'Chain #1', value: 'WE2 (Google Trust Services)' },
    { label: 'SAN', value: '*.google.com' },
    { label: 'SAN', value: 'youtube.com' },
  ]);
});

test('hostDetailRows handles SNI block causes, NXDOMAIN, and legacy v1 reports cleanly', () => {
  const blocked = {
    Group: 'Blocked',
    IP: '198.51.100.2',
    Port: 443,
    Sni: 'blocked.example',
    Alive: {
      Code: 'DETECTED',
      Reason: 'CHECKERS_WEBHOST_ERR_BLOCKED_BY_SNI',
      Details: [{ Endpoint: 'blocked.example', Detail: 'tcp: connection reset' }],
    },
  };
  assert.equal(hasHostCertificate(blocked), false);
  const blockedRows = rowMap(hostDetailRows(blocked));
  assert.equal(blockedRows.get('Alive')?.value, 'Blocked by SNI; blocked.example => tcp: connection reset');
  assert.equal(blockedRows.get('Alive')?.kind, 'status');
  assert.equal(blockedRows.get('Alive')?.tone, 'detected');
  assert.equal(blockedRows.get('Alive')?.icon, 'error');
  assert.equal(blockedRows.has('HTTP'), false);
  assert.equal(blockedRows.has('TLS'), false);

  const nx = {
    Group: 'Facebook',
    Port: 443,
    Alive: {
      Code: 'DETECTED',
      Reason: 'CHECKERS_WEBHOST_ERR_DNS_NOT_FOUND',
      Details: [{ Endpoint: 'www.facebook.com', Detail: 'no such host (NXDOMAIN)' }],
    },
  };
  const nxRows = rowMap(hostDetailRows(nx));
  assert.equal(nxRows.get('Group')?.value, 'Facebook');
  assert.equal(nxRows.get('Port')?.value, '443');
  assert.equal(nxRows.get('Alive')?.value, 'dns: NXDOMAIN; www.facebook.com => no such host (NXDOMAIN)');
  assert.equal(nxRows.get('Alive')?.kind, 'status');
  assert.equal(nxRows.get('Alive')?.tone, 'detected');
  assert.equal(nxRows.get('Alive')?.icon, 'error');
  assert.deepEqual(formatCertValidity(undefined, '2027-01-05T00:00:00Z', new Date('2026-11-29T00:00:00Z')), {
    label: 'Expires',
    value: '2027-01-05',
    warning: false,
  });
  assert.deepEqual(formatCertValidity('2027-01-01T00:00:00Z', '2028-01-01T00:00:00Z', new Date('2026-11-29T00:00:00Z')), {
    label: 'Period',
    value: '2027-01-01 .. 2028-01-01',
    warning: true,
    issue: 'not yet valid',
  });
});

test('hostCertWarningSummary flags self-signed, mismatch, expired, and not-yet-valid certs', () => {
  const now = new Date('2026-11-29T12:00:00Z');
  assert.equal(hostCertWarningSummary({}, now), '');
  assert.equal(hostCertWarningSummary({
    Tls: { V: '1.3', NotBefore: '2026-01-01T00:00:00Z', NotAfter: '2027-01-01T00:00:00Z' },
  }, now), '');
  assert.equal(hostCertWarningSummary({
    Tls: {
      V: '1.3',
      SelfSigned: true,
      Untrusted: true,
      HostnameMismatch: true,
      NotBefore: '2026-01-01T00:00:00Z',
      NotAfter: '2026-11-28T00:00:00Z',
    },
  }, now), 'Self-signed; hostname mismatch; expired');
  assert.equal(hostCertWarningSummary({
    Tls: { V: '1.3', Untrusted: true, NotBefore: '2026-01-01T00:00:00Z', NotAfter: '2026-11-28T00:00:00Z' },
  }, now), 'Untrusted; expired');
  assert.equal(hostCertWarningSummary({
    Tls: { V: '1.3', Untrusted: true, NotBefore: '2026-01-01T00:00:00Z', NotAfter: '2027-01-01T00:00:00Z' },
  }, now), 'Untrusted');
  assert.equal(hostCertWarningSummary({
    Tls: { V: '1.3', NotAfter: '2026-11-28T00:00:00Z' },
  }, now), 'Expired');
  assert.equal(hostCertWarningSummary({
    Tls: { V: '1.3', NotBefore: '2026-12-01T00:00:00Z', NotAfter: '2027-12-01T00:00:00Z' },
  }, now), 'Not yet valid');
});

test('hostTotalTimingMs sums available TCP, TLS, and HTTP timings', () => {
  assert.equal(hostTotalTimingMs(null), null);
  assert.equal(hostTotalTimingMs({}), null);
  assert.equal(hostTotalTimingMs({ TcpMs: null, TlsMs: null, HttpMs: null }), null);
  assert.equal(hostTotalTimingMs({ TcpMs: 0 }), 0);
  assert.equal(hostTotalTimingMs({ TcpMs: 8 }), 8);
  assert.equal(hostTotalTimingMs({ TcpMs: 9, TlsMs: 14, HttpMs: 28 }), 51);
  assert.equal(hostTotalTimingMs({ TcpMs: 0, TlsMs: 257, HttpMs: 192 }), 449);
});

test('hostDetailRows and hostCertificateRows show Valid status and ignore legacy certs without metadata', () => {
  const now = new Date('2026-11-29T12:00:00Z');
  const validHost = {
    Tls: {
      V: '1.3',
      Issuer: 'Let\'s Encrypt',
      NotBefore: '2026-10-01T00:00:00Z',
      NotAfter: '2027-01-01T00:00:00Z',
      Fingerprint: 'abcdef123456',
      SelfSigned: false,
      HostnameMismatch: false,
      Cn: 'valid.example',
    },
  };
  const validDetails = rowMap(hostDetailRows(validHost, now));
  assert.deepEqual(validDetails.get('Certificate'), {
    label: 'Certificate',
    value: 'Valid',
    kind: 'status',
    tone: 'ok',
    icon: 'check',
  });
  const validCertRows = hostCertificateRows(validHost, now);
  assert.deepEqual(validCertRows[0], {
    label: 'Status',
    value: 'Valid',
    kind: 'status',
    tone: 'ok',
    icon: 'check',
  });

  const expiredHost = {
    Tls: {
      V: '1.3',
      NotBefore: '2026-01-01T00:00:00Z',
      NotAfter: '2026-11-28T00:00:00Z',
      Cn: 'expired.example',
    },
  };
  assert.deepEqual(rowMap(hostDetailRows(expiredHost, now)).get('Certificate'), {
    label: 'Certificate',
    value: 'Expired',
    kind: 'status',
    tone: 'warning',
    icon: 'warning',
  });
  assert.deepEqual(hostCertificateRows(expiredHost, now)[0], {
    label: 'Status',
    value: 'Expired',
    kind: 'status',
    tone: 'warning',
    icon: 'warning',
  });

  const uncheckedHost = {
    Tls: {
      V: '1.3',
      Issuer: 'Let\'s Encrypt',
      NotBefore: '2026-10-01T00:00:00Z',
      NotAfter: '2027-01-01T00:00:00Z',
      Fingerprint: 'abcdef123456',
      HostnameUnchecked: true,
      Cn: 'valid.example',
    },
  };
  assert.deepEqual(rowMap(hostDetailRows(uncheckedHost, now)).get('Certificate'), {
    label: 'Certificate',
    value: 'Valid (no hostname check)',
    kind: 'status',
    tone: 'ok',
    icon: 'check',
  });
  assert.deepEqual(hostCertificateRows(uncheckedHost, now)[0], {
    label: 'Status',
    value: 'Valid (no hostname check)',
    kind: 'status',
    tone: 'ok',
    icon: 'check',
  });

  const legacyHost = { Tls: { V: '1.3', Cn: 'legacy.example' } };
  assert.equal(rowMap(hostDetailRows(legacyHost, now)).has('Certificate'), false);
  assert.equal(hostCertificateRows(legacyHost, now).some(row => row.label === 'Status'), false);

  const localHost = {
    Group: 'Instagram',
    IP: '127.0.0.2',
    IpKind: 'loopback',
    Port: 443,
    Sni: 'www.instagram.com',
    Alive: {
      Code: 'DETECTED',
      Reason: 'CHECKERS_WEBHOST_ERR_DNS_LOCAL_ADDR',
      Msg: 'dns: local IP',
      Details: [{ Endpoint: 'www.instagram.com', Detail: '127.0.0.2 (loopback)' }],
    },
  };
  const localRows = rowMap(hostDetailRows(localHost, now));
  assert.deepEqual(localRows.get('Address type'), {
    label: 'Address type',
    value: 'Loopback — non-public (local) address; public internet hosts are expected to resolve to a public IP.',
    kind: 'status',
    tone: 'warning',
    icon: 'warning',
  });
  assert.equal(localRows.get('Alive')?.tone, 'detected');
  assert.equal(localRows.get('Alive')?.value, 'dns: local IP; www.instagram.com => 127.0.0.2 (loopback)');

  const unspecHost = { Group: 'Zero', IP: '0.0.0.0', IpKind: 'unspecified', Port: 443 };
  assert.equal(rowMap(hostDetailRows(unspecHost, now)).get('Address type')?.value,
    'Unspecified — non-public (local) address; public internet hosts are expected to resolve to a public IP.');
});
