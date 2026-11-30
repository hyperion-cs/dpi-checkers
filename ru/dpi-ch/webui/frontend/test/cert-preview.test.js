import assert from 'node:assert/strict';
import test from 'node:test';
import { certificatePreview, truncateCertName } from '../src/app/results/webhost/hosts.js';

test('short CN + oversized Traefik SAN uses middle truncation and ... link', () => {
  const traefikSan = '08ed368b10b71092b70c07d1cf0ffd09.8207376e96f60e1b221f9b83d2dabb61.traefik.default';
  const result = certificatePreview({ Cn: 'TRAEFIK DEFAULT CERT', San: [traefikSan] });
  assert.equal(result.cn, 'TRAEFIK DEFAULT CERT');
  assert.equal(result.san, '08ed368b10...b61.traefik.default');
  assert.equal(Array.from(result.san).length, 32);
  assert.equal(result.moreLabel, '...');
});

test('normal 2-SAN Discord certificate shows both without expand link', () => {
  const result = certificatePreview({ Cn: 'discord.com', San: ['discord.com', '*.discord.com'] });
  assert.deepEqual(result, {
    cn: 'discord.com',
    san: 'discord.com, *.discord.com',
    moreLabel: '',
  });
});

test('mixed short and long SANs prioritize primary short domains without mutating input', () => {
  const rawSan = [
    '08ed368b10b71092b70c07d1cf0ffd09.traefik.default',
    'edge-node-42.cdn.example.org',
    '*.example.org',
    'example.org',
  ];
  const snapshot = rawSan.slice();
  const result = certificatePreview({ San: rawSan });
  assert.deepEqual(rawSan, snapshot);
  assert.deepEqual(result, {
    cn: '',
    san: 'example.org, *.example.org',
    moreLabel: '+2',
  });
});

test('one short SAN plus one oversized SAN hides the oversized one behind +1', () => {
  const result = certificatePreview({
    San: ['short.com', '08ed368b10b71092b70c07d1cf0ffd09.traefik.default'],
  });
  assert.deepEqual(result, {
    cn: '',
    san: 'short.com',
    moreLabel: '+1',
  });
});

test('many short SANs show up to 3 primary entries within budget', () => {
  const result = certificatePreview({
    San: ['www.ya.ru', 'ya.ru', 'm.ya.ru', 'yandex.ru', '*.yandex.ru'],
  });
  assert.deepEqual(result, {
    cn: '',
    san: 'ya.ru, yandex.ru, *.yandex.ru',
    moreLabel: '+2',
  });
});

test('long CNs without SANs truncate appropriately and expose ... link', () => {
  const prose = certificatePreview({ Cn: 'Very Long Enterprise Root Certificate Authority 2026' });
  assert.equal(prose.cn, 'Very Long Enterprise Root Cer...');
  assert.equal(prose.san, '');
  assert.equal(prose.moreLabel, '...');

  const wildcard = truncateCertName('*.very-long-internal-service.subdomain.example.com');
  assert.equal(wildcard.truncated, true);
  assert.ok(wildcard.text.startsWith('*.'));
  assert.ok(wildcard.text.endsWith('domain.example.com'));
  assert.equal(Array.from(wildcard.text).length, 32);

  const wildPreview = certificatePreview({ Cn: '*.very-long-internal-service.subdomain.example.com' });
  assert.equal(wildPreview.moreLabel, '...');
});
