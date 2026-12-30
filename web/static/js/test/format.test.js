import { about, ago, bytes, clock, count, counted, dateTime, day, hash, hourMinute, kindsWord, link, liveBytes, livePart, middle, part, speed, timeOfDay, versionWords } from '../core/format.js';
import { equal, test } from './runner.js';

test('sizes take three figures at most, in Windows units, rounding into the next', () => {
  equal(bytes(0), '0 B');
  equal(bytes(512), '512 B');
  equal(bytes(1536), '1.5 KB');
  equal(bytes(239104512), '228 MB');
  equal(bytes(6.9 * 1024 ** 3), '6.9 GB');
  equal(bytes(6.6 * 1024 ** 3), '6.6 GB', 'a size that rounds to two figures drops the zero');
  equal(bytes(6.634 * 1024 ** 3), '6.63 GB');
  equal(bytes(14.1 * 1024 ** 3), '14.1 GB');
  equal(bytes(1.24 * 1024 ** 4), '1.24 TB');
  equal(bytes(2 * 1024 ** 2), '2 MB');
  equal(bytes(99.97 * 1024 ** 2), '100 MB');
  equal(bytes(1023.99 * 1024), '1 MB', 'rounding carries to the next unit');
  equal(bytes(999 * 1024), '999 KB');
  equal(bytes(999.6 * 1024), '0.98 MB', 'from 1000 of a unit, rounding too, the next: never four figures');
  equal(bytes(1000 * 1024), '0.98 MB');
  equal(bytes(1010 * 1024 ** 2), '0.99 GB');
  equal(bytes(999), '999 B');
  equal(bytes(1000), '0.98 KB');
  equal(bytes(-1), '–');
  equal(bytes(NaN), '–');
});

test('a part of a whole is in the whole’s one unit', () => {
  equal(part(4.6 * 1024 ** 3, 6.9 * 1024 ** 3), '4.6 / 6.9 GB');
  equal(part(512 * 1024 ** 2, 6.9 * 1024 ** 3), '0.5 / 6.9 GB');
  equal(part(3, 24), '3 / 24 B');
  equal(part(512 * 1024, 1010 * 1024), '0.5 / 0.99 MB', 'a whole of 1000 of a unit or more in the next');
});

test('the whole queue’s time left is in words', () => {
  equal(about(20000), 'less than a minute');
  equal(about(60000), 'about 1 minute');
  equal(about(4 * 60000 + 10000), 'about 4 minutes');
  equal(about(3 * 3600000), 'about 3 hours');
  equal(about(3 * 86400000), 'about 3 days');
});

test('the live figures, a speed and a download’s Done, keep one decimal so their width holds', () => {
  const MB = 1024 ** 2;
  equal(speed(41.3 * MB), '41.3 MB/s');
  equal(speed(8 * MB), '8.0 MB/s');
  equal(speed(120.3 * MB), '120.3 MB/s');
  equal(speed(512), '0.5 KB/s', 'KB is the least unit');
  equal(speed(0), '0.0 KB/s');
  equal(speed(999.97 * MB), '1.0 GB/s', 'the next unit from 1000, so never wider than 999.9');
  equal(speed(undefined), '–');
  equal(livePart(228.4 * MB, 512 * MB), '228.4 / 512.0 MB');
  equal(livePart(4.6 * 1024 ** 3, 6.9 * 1024 ** 3), '4.6 / 6.9 GB');
  equal(livePart(0, 218 * MB), '0.0 / 218.0 MB');
  equal(livePart(1, NaN), '–');
  equal(liveBytes(228.4 * MB), '228.4 MB');
});

test('clock shows time left', () => {
  equal(clock(58000), '0:58');
  equal(clock(368000), '6:08');
  equal(clock(3723000), '1:02:03');
  equal(clock(-5), '–');
});

test('ago is compact', () => {
  const now = Date.UTC(2026, 9, 28, 12);
  const before = (s) => new Date(now - s * 1000);
  equal(ago(before(30), now), 'now');
  equal(ago(before(5 * 60), now), '5 min');
  equal(ago(before(3 * 3600), now), '3 h');
  equal(ago(before(2 * 86400), now), '2d');
  equal(ago(before(21 * 86400), now), '3w');
  equal(ago(before(120 * 86400), now), '4mo');
  equal(ago(before(800 * 86400), now), '2y');
  equal(ago('not a date', now), '–');
});

test('counts group thousands and their noun agrees', () => {
  equal(count(20000), '20,000');
  equal(counted(1, 'model'), '1 model');
  equal(counted(12480, 'model'), '12,480 models');
});

test('dates in tables are Today, Yesterday, then day and month, with a year not this one', () => {
  const now = new Date(2026, 10, 4, 15).getTime();
  equal(day(new Date(2026, 10, 4, 1), now), 'Today');
  equal(day(new Date(2026, 10, 3, 23), now), 'Yesterday');
  equal(day(new Date(2026, 10, 2, 9), now), '2 Nov');
  equal(day(new Date(2025, 7, 28), now), '28 Aug 2025');
  equal(day('nope', now), '–');
});

test('a date and time, and a time of day, pad', () => {
  equal(dateTime(new Date(2026, 10, 4, 14, 2)), '4 Nov 2026, 14:02');
  equal(timeOfDay(new Date(2026, 9, 28, 4, 5, 6)), '04:05:06');
  equal(hourMinute(new Date(2026, 9, 28, 4, 5, 6)), '04:05', 'Activity’s, without seconds');
});

test('hashes, links and paths are cut as design.md says', () => {
  equal(hash('9f3a1c07aa55bb66cc77dd88ee99e21b'), '9f3a1c07…e21b');
  equal(hash(''), '–');
  equal(link('https://civitai.com/models/133005?token=secret'), 'civitai.com/models/133005');
  equal(middle('D:\\Models\\loras\\SDXL\\styles\\paper_cutout_v12.safetensors', 44), 'D:\\…\\styles\\paper_cutout_v12.safetensors');
  equal(middle('loras/SDXL', 40), 'loras/SDXL');
});

test('a kind said of many, and a version with one v', () => {
  equal(kindsWord('LoRA'), 'LoRAs');
  equal(kindsWord('VAE'), 'VAEs');
  equal(kindsWord('Upscalers'), 'Upscalers');
  equal(kindsWord('Other'), 'Other');
  equal(kindsWord('LLM'), 'LLM');
  equal(versionWords('1.2'), 'v1.2');
  equal(versionWords('V5.0'), 'V5.0');
  equal(versionWords('v0.4.1'), 'v0.4.1');
  equal(versionWords(''), '');
});
