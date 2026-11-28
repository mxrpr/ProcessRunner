import { GLOBAL_SETTINGS, globalDefault, PROCESS_SETTINGS, secretChoices } from './setting-fields';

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
    expect(names(GLOBAL_SETTINGS)).toContain('outboundAllow');
    expect(names(PROCESS_SETTINGS)).not.toContain('outboundAllow');
    expect(names(PROCESS_SETTINGS)).not.toContain('serverLogLevel');
    expect(names(GLOBAL_SETTINGS)).toContain('serverLogLevel');
    expect(names(GLOBAL_SETTINGS)).not.toContain('timerEnabled');
    expect(names(GLOBAL_SETTINGS)).toContain('runRetentionDays');
    expect(names(PROCESS_SETTINGS)).not.toContain('runRetentionDays');
  });
});

describe('secretChoices', () => {
  const secrets = [
    { name: 'smtp', host: 'smtp.example.com:587' },
    { name: 'hook-a', host: 'webhook' },
    { name: 'ai', host: 'https://api.example.com' },
    { name: 'hook-b', host: 'webhook' },
  ];
  const field = (name: string) =>
    PROCESS_SETTINGS.flatMap((s) => s.fields).find((f) => f.name === name)!;

  it('offers only webhook secrets for the webhook signature', () => {
    expect(secretChoices(field('webhookSecret'), secrets).map((s) => s.name)).toEqual([
      'hook-a',
      'hook-b',
    ]);
    expect(secretChoices(field('webhookSecret'), secrets.slice(0, 1))).toEqual([]);
  });

  it('offers every secret for the other secret fields', () => {
    expect(secretChoices(field('smtpSecret'), secrets)).toEqual(secrets);
  });
});
