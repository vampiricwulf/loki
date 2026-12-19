import { Database } from '../main/database';

jest.mock('electron', () => ({ app: {} }));

// The viewer and the media server write to one WAL database. SQLite before
// 3.51.3 can corrupt it when two connections write or checkpoint at the same
// instant (https://www.sqlite.org/wal.html, the WAL-reset bug).
test('the SQLite in use has the WAL-reset fix', async () => {
  const db = new Database(':memory:');
  const { version } = await db.get('SELECT sqlite_version() AS version');
  await db.close();
  const [major, minor, patch] = version.split('.').map(Number);
  expect(major * 1000000 + minor * 1000 + patch).toBeGreaterThanOrEqual(
    3051003
  );
});
