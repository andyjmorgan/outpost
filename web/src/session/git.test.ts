import { describe, expect, it } from 'vitest'
import { splitDiff } from './git'

describe('splitDiff', () => {
  it('finds each file by its path, quoted or not', () => {
    const diff = [
      'diff --git a/plain.txt b/plain.txt',
      'index 1..2 100644',
      '--- a/plain.txt',
      '+++ b/plain.txt',
      '@@ -1 +1 @@',
      '-a',
      '+b',
      'diff --git "a/caf\\303\\251.txt" "b/caf\\303\\251.txt"',
      'new file mode 100644',
      '--- /dev/null',
      '+++ "b/caf\\303\\251.txt"',
      '@@ -0,0 +1 @@',
      '+x',
      'diff --git a/with space.txt b/with space.txt',
      '--- a/with space.txt\t',
      '+++ b/with space.txt\t',
      '@@ -1 +1 @@',
      '-y',
      '+z',
      'diff --git a/both.sh b/both.sh',
      'old mode 100644',
      'new mode 100755',
      'index 1..2',
      '--- a/both.sh',
      '+++ b/both.sh',
      '@@ -1 +1 @@',
      '-a',
      '+b',
      'diff --git a/run.sh b/run.sh',
      'old mode 100644',
      'new mode 100755',
      'diff --git a/old.txt b/new.txt',
      'similarity index 100%',
      'rename from old.txt',
      'rename to new.txt',
      'diff --git a/gone.txt b/gone.txt',
      'deleted file mode 100644',
      '--- a/gone.txt',
      '+++ /dev/null',
      '@@ -1 +0,0 @@',
      '-bye',
    ].join('\n')
    const parts = splitDiff(diff)
    expect([...parts.keys()]).toEqual(['plain.txt', 'café.txt', 'with space.txt', 'both.sh', 'run.sh', 'new.txt', 'gone.txt'])
    expect(parts.get('café.txt')).toEqual({ kind: 'added', text: 'new file mode 100644\n@@ -0,0 +1 @@\n+x' })
    expect(parts.get('both.sh')?.text).toBe('old mode 100644\nnew mode 100755\n@@ -1 +1 @@\n-a\n+b')
    expect(parts.get('with space.txt')?.text).toBe('@@ -1 +1 @@\n-y\n+z')
    expect(parts.get('run.sh')).toEqual({ kind: 'modified', text: 'old mode 100644\nnew mode 100755' })
    expect(parts.get('new.txt')).toEqual({ kind: 'renamed', text: 'similarity index 100%\nrename from old.txt\nrename to new.txt' })
    expect(parts.get('gone.txt')?.kind).toBe('deleted')
  })
})
