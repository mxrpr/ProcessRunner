import { TestBed } from '@angular/core/testing';
import { provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { RUNNER_TYPES } from '../editor/runner-types';
import { Help } from './help';
import { HelpLink } from './help-link';

describe('Help', () => {
  const scrolled: string[] = [];
  beforeAll(() => {
    // jsdom has no layout, so no scrollIntoView.
    Element.prototype.scrollIntoView = function (this: Element) {
      scrolled.push(this.id);
    };
  });

  it('has a section per element type, with its inputs and outputs, and one for comments', () => {
    TestBed.configureTestingModule({ providers: [provideRouter([])] });
    const f = TestBed.createComponent(Help);
    f.detectChanges();
    const el = f.nativeElement as HTMLElement;
    expect(RUNNER_TYPES).toHaveLength(17);
    for (const t of RUNNER_TYPES) {
      const section = el.querySelector(`section[id="el-${t.type}"]`);
      expect(section?.querySelector('h3')?.textContent?.trim(), t.type).toBe(t.title);
    }
    expect(el.querySelector('#el-comment h3')?.textContent?.trim()).toBe('Comment');
    const http = el.querySelector('#el-http_request')!.textContent!;
    expect(http).toContain('url: URL to call');
    expect(http).toContain('status: HTTP status code');
    expect(http).toContain('json:<name>');
    expect(el.querySelector('#el-if')!.textContent).toContain('Outputs: none');
    for (const id of ['editor', 'data', 'map-data'])
      expect(el.querySelector('#' + id)).not.toBeNull();
  });

  it('scrolls to the section the URL names', async () => {
    TestBed.configureTestingModule({
      providers: [provideRouter([{ path: 'help', component: Help }])],
    });
    const harness = await RouterTestingHarness.create();
    scrolled.length = 0;
    await harness.navigateByUrl('/help#el-wait');
    harness.detectChanges();
    expect(scrolled).toEqual(['el-wait']);
    await TestBed.inject(Router).navigateByUrl('/help#data');
    harness.detectChanges();
    expect(scrolled).toEqual(['el-wait', 'data']);
  });
});

describe('HelpLink', () => {
  const link = (inputs: Record<string, string>) => {
    TestBed.configureTestingModule({ providers: [provideRouter([])] });
    const f = TestBed.createComponent(HelpLink);
    for (const [k, v] of Object.entries(inputs)) f.componentRef.setInput(k, v);
    f.detectChanges();
    return (f.nativeElement as HTMLElement).querySelector('a')!;
  };

  it("points to the element type's section, in a new tab", () => {
    const a = link({ type: 'http_request', title: 'HTTP request' });
    expect(a.getAttribute('href')).toBe('/help#el-http_request');
    expect(a.getAttribute('aria-label')).toBe('Help for HTTP request');
    expect(a.getAttribute('target')).toBe('_blank');
  });

  it('points to the editor help without a type', () => {
    expect(link({ title: 'Process settings' }).getAttribute('href')).toBe('/help#editor');
  });
});
