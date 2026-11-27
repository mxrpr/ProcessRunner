import { tilePath } from './grid-lines';

describe('tilePath', () => {
  it('draws the tile edge lines for the major grid', () => {
    expect(tilePath(50, 50, false)).toBe('M0 0V50M0 0H50');
  });
  it('draws the inner lines only for the minor grid', () => {
    expect(tilePath(10, 50, true)).toBe(
      'M10 0V50M0 10H50M20 0V50M0 20H50M30 0V50M0 30H50M40 0V50M0 40H50',
    );
  });
});
