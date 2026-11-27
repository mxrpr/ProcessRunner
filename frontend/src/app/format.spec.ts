import { Run, Step } from './api';
import { formatBytes, formatDuration, percent, relativeTime, runDurationMs } from './format';

describe('formatBytes', () => {
  it('picks the unit', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(1023)).toBe('1023 B');
    expect(formatBytes(1024)).toBe('1.0 KiB');
    expect(formatBytes(1536)).toBe('1.5 KiB');
    expect(formatBytes(3 * 1024 ** 3)).toBe('3.0 GiB');
    expect(formatBytes(2048 * 1024 ** 4)).toBe('2048.0 TiB');
  });
  it('rejects bad input', () => {
    expect(formatBytes(-1)).toBe('-');
    expect(formatBytes(NaN)).toBe('-');
  });
});

describe('formatDuration', () => {
  it('scales from ms to days', () => {
    expect(formatDuration(0)).toBe('0 ms');
    expect(formatDuration(999)).toBe('999 ms');
    expect(formatDuration(1000)).toBe('1.0 s');
    expect(formatDuration(12_300)).toBe('12.3 s');
    expect(formatDuration(60_000)).toBe('1m 00s');
    expect(formatDuration(245_000)).toBe('4m 05s');
    expect(formatDuration(3_600_000)).toBe('1h 0m');
    expect(formatDuration(11_520_000)).toBe('3h 12m');
    expect(formatDuration(187_200_000)).toBe('2d 4h');
  });
  it('rejects bad input', () => {
    expect(formatDuration(-5)).toBe('-');
    expect(formatDuration(Infinity)).toBe('-');
  });
});

describe('relativeTime', () => {
  const now = Date.parse('2026-01-02T12:00:00Z');
  it('counts back from now', () => {
    expect(relativeTime('2026-01-02T11:59:55Z', now)).toBe('just now');
    expect(relativeTime('2026-01-02T11:59:15Z', now)).toBe('45 s ago');
    expect(relativeTime('2026-01-02T11:55:00Z', now)).toBe('5 min ago');
    expect(relativeTime('2026-01-02T09:00:00Z', now)).toBe('3 h ago');
    expect(relativeTime('2025-12-31T12:00:00Z', now)).toBe('2 d ago');
  });
  it('handles future and invalid times', () => {
    expect(relativeTime('2026-01-02T12:05:00Z', now)).toBe('just now');
    expect(relativeTime('not a date', now)).toBe('-');
  });
});

describe('runDurationMs', () => {
  const step = (nodeId: string, durationMs: number) => ({ nodeId, durationMs }) as Step;
  it('sums top-level steps only', () => {
    const run = {
      steps: [
        step('a', 10),
        step('call1', 100),
        step('call1/x', 60),
        step('call1/y', 30),
        step('b', 5),
      ],
    } as Run;
    expect(runDurationMs(run)).toBe(115);
    expect(runDurationMs({ steps: [] as Step[] } as Run)).toBe(0);
  });
});

describe('percent', () => {
  it('clamps and handles a zero total', () => {
    expect(percent(1, 4)).toBe(25);
    expect(percent(5, 4)).toBe(100);
    expect(percent(1, 0)).toBe(0);
  });
});
