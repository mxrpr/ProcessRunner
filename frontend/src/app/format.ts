// Small display helpers for the dashboard and run tables.
import { Run } from './api';

const UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];

/** 1536 -> "1.5 KiB". Negative or non-finite input gives "-". */
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '-';
  let i = 0;
  while (n >= 1024 && i < UNITS.length - 1) {
    n /= 1024;
    i++;
  }
  return i === 0 ? `${n} B` : `${n.toFixed(1)} ${UNITS[i]}`;
}

/** 850 -> "850 ms", 12300 -> "12.3 s", 245000 -> "4m 05s", then "3h 12m" and "2d 4h". */
export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '-';
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  const s = Math.floor(ms / 1000);
  const [d, h, m] = [Math.floor(s / 86400), Math.floor(s / 3600) % 24, Math.floor(s / 60) % 60];
  if (d) return `${d}d ${h}h`;
  if (h) return `${h}h ${m}m`;
  return `${m}m ${String(s % 60).padStart(2, '0')}s`;
}

/** Time since iso as "just now", "45 s ago", "5 min ago", "3 h ago" or "2 d ago"; future times (clock skew) are "just now". */
export function relativeTime(iso: string, now: number): string {
  const s = Math.floor((now - Date.parse(iso)) / 1000);
  if (Number.isNaN(s)) return '-';
  if (s < 10) return 'just now';
  if (s < 60) return `${s} s ago`;
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return `${Math.floor(s / 86400)} d ago`;
}

/** Wall time of a run: the sum of its top-level steps. Nested steps (node id "call/...") are already inside their call step. */
export function runDurationMs(run: Run): number {
  return run.steps.reduce((sum, s) => (s.nodeId.includes('/') ? sum : sum + s.durationMs), 0);
}

/** used/total as a 0..100 percentage for bars; 0 when total is not positive. */
export function percent(used: number, total: number): number {
  return total > 0 ? Math.min(100, Math.max(0, (used / total) * 100)) : 0;
}
