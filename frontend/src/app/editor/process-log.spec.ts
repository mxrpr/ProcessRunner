import { filterLines, lineLevel } from './process-log';

const lines = [
  'time=2026-11-27T10:00:00.000Z level=DEBUG msg="step started" run=r1 node=a type=start',
  'time=2026-11-27T10:00:00.001Z level=INFO msg="run started" run=r1 startedBy=ed',
  // A value that holds "level=ERROR" is quoted by slog and must not count as the line's level.
  'time=2026-11-27T10:00:00.002Z level=INFO msg="step finished" run=r1 outputs="map[x: level=ERROR ]"',
  'time=2026-11-27T10:00:00.003Z level=WARN msg="script exit code is not 0" run=r1 exit=3',
  'time=2026-11-27T10:00:00.004Z level=ERROR msg="run finished" run=r1 status=failed',
  'a line without a level',
];

describe('lineLevel', () => {
  it('reads the first level= of a line', () => {
    expect(lines.map(lineLevel)).toEqual(['DEBUG', 'INFO', 'INFO', 'WARN', 'ERROR', '']);
  });
});

describe('filterLines', () => {
  it('keeps every line without a filter', () => {
    expect(filterLines(lines, '')).toEqual(lines);
  });

  it('keeps the chosen level and above', () => {
    expect(filterLines(lines, 'DEBUG')).toEqual(lines.slice(0, 5));
    expect(filterLines(lines, 'INFO')).toEqual(lines.slice(1, 5));
    expect(filterLines(lines, 'WARN')).toEqual([lines[3], lines[4]]);
    expect(filterLines(lines, 'ERROR')).toEqual([lines[4]]);
  });
});
