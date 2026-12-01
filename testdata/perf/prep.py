"""Frozen temporary copy (0700) of the authorized logs of one project.

usage: python3 -I prep.py <home> <config.json> <project slug> <out dir> [content policy]
Only claude2 transcripts of the project and Codex rollouts whose session cwd is
inside its roots are copied, newest first, up to the budgets. The sources are
only read. Delete <out dir> after measuring: it holds raw text.
"""
import glob, json, os, re, shutil, sys

home, config, slug, out = sys.argv[1:5]
policy = sys.argv[5] if len(sys.argv) > 5 else 'metadata'
os.umask(0o077)
project = next(p for p in json.load(open(config))['projects'] if p['slug'] == slug)
roots = project['roots']
inside = lambda cwd: any(cwd == r or cwd.startswith(r + '/') for r in roots)


def meta_cwd(path):
    try:
        with open(path, 'rb') as f:
            return json.loads(f.readline())['payload']['cwd']
    except Exception:
        return ''


def copy(base, files, budget, dest):
    total = n = 0
    for f in sorted(files, key=lambda f: (-os.path.getmtime(f), f)):
        size = os.path.getsize(f)
        if os.path.islink(f) or total + size > budget:
            continue
        d = os.path.join(out, dest, os.path.relpath(f, base))
        os.makedirs(os.path.dirname(d), exist_ok=True)
        shutil.copyfile(f, d)
        total += os.path.getsize(d)
        n += 1
    print(dest, 'files', n, 'bytes', total)


c = os.path.join(home, '.claude-conta2/projects')
prefixes = [re.sub(r'[^A-Za-z0-9]', '-', r) for r in roots]
dirs = [d for d in os.listdir(c) if any(d == p or d.startswith(p + '-') for p in prefixes)]
copy(c, [f for d in dirs for f in glob.glob(os.path.join(c, d, '**/*.jsonl'), recursive=True)],
     150_000_000, 'claude/projects')
x = os.path.join(home, '.codex/sessions')
copy(x, [f for f in glob.glob(x + '/**/rollout-*.jsonl', recursive=True) if inside(meta_cwd(f))],
     105_000_000, 'codex/sessions')

json.dump({'projects': [{'slug': 'perf', 'roots': roots, 'content_policy': policy, 'sources': [
    {'provider': 'claude', 'account': 'claude2'}, {'provider': 'codex', 'account': 'codex'}]}]},
          open(os.path.join(out, 'request.json'), 'w'))
