import { GLOBAL_SETTINGS, globalDefault, PROCESS_SETTINGS } from './setting-fields';

const GLOBALS = {
  smtpHost: 'smtp.example.com',
  smtpUser: 'admin',
  smtpSecret: 'smtp',
  imapHost: 'imap.example.com',
  aiProvider: 'openai',
  aiModel: 'llama3',
  logLevel: 'warn',
};
const [SMTP, IMAP, AI, LOG] = PROCESS_SETTINGS;

function of(own: Record<string, string>) {
  return (name: string) => own[name] ?? '';
}

describe('globalDefault', () => {
  it('gives the global value while the process does not set the section itself', () => {
    expect(globalDefault(SMTP, 'smtpHost', GLOBALS, of({}))).toBe('smtp.example.com');
    expect(globalDefault(SMTP, 'smtpSecret', GLOBALS, of({}))).toBe('smtp');
    expect(globalDefault(SMTP, 'smtpPort', GLOBALS, of({}))).toBe('');
    // Fields without the host do not make the section the process's own.
    expect(globalDefault(SMTP, 'smtpUser', GLOBALS, of({ smtpPort: '25' }))).toBe('admin');
  });

  it('gives nothing of a section once the process sets its anchor', () => {
    const own = of({ smtpHost: 'mail.other.example' });
    expect(globalDefault(SMTP, 'smtpUser', GLOBALS, own)).toBe('');
    expect(globalDefault(SMTP, 'smtpSecret', GLOBALS, own)).toBe('');
    // Another section is not affected.
    expect(globalDefault(IMAP, 'imapHost', GLOBALS, own)).toBe('imap.example.com');
  });

  it('takes any of the AI anchors', () => {
    for (const anchor of ['aiProvider', 'aiBaseURL', 'aiSecret']) {
      expect(globalDefault(AI, 'aiModel', GLOBALS, of({ [anchor]: 'x' }))).toBe('');
    }
    expect(globalDefault(AI, 'aiModel', GLOBALS, of({ aiFallback: 'false' }))).toBe('llama3');
  });

  it('falls back field by field in a section without anchors', () => {
    expect(globalDefault(LOG, 'logLevel', GLOBALS, of({ logEnabled: 'false' }))).toBe('warn');
  });
});

describe('setting sections', () => {
  it('have the timer and the webhook only per process and the server log only globally', () => {
    const names = (s: typeof PROCESS_SETTINGS) => s.flatMap((x) => x.fields.map((f) => f.name));
    expect(names(PROCESS_SETTINGS)).toContain('timerEnabled');
    expect(names(PROCESS_SETTINGS)).toEqual(
      expect.arrayContaining(['webhookEnabled', 'webhookSecret']),
    );
    expect(names(GLOBAL_SETTINGS)).not.toContain('webhookEnabled');
    expect(names(GLOBAL_SETTINGS)).not.toContain('webhookSecret');
    expect(names(PROCESS_SETTINGS)).not.toContain('serverLogLevel');
    expect(names(GLOBAL_SETTINGS)).toContain('serverLogLevel');
    expect(names(GLOBAL_SETTINGS)).not.toContain('timerEnabled');
  });
});
