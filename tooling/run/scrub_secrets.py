"""Blank out sign-in tokens and keys in a collected run folder (fork addition).

run.sh stop calls this on <run folder>/work after copying it out of the box. The agent inside the
box holds a model sign-in while it works; if it ever printed it (env output, a debug dump, a page
a target tricked it into writing), the copy on the host must not keep it. Text files only, up to
50 MB each; binary files are left alone. Prints how many values were blanked, never the values.

  python3 -I scrub_secrets.py <folder>
"""
import os
import re
import sys

PATTERNS = [
    re.compile(rb"sk-ant-[a-z]{2,8}[0-9]{0,3}-[A-Za-z0-9_-]{20,}"),       # Anthropic API keys and OAuth tokens
    re.compile(rb"\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{32,}"),    # OpenAI-style API keys
    re.compile(rb"\b(?:gh[opusr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})"),  # GitHub tokens
    re.compile(rb"\bartexrun_[A-Za-z0-9_-]{16,}"),                        # artex run tokens
    re.compile(rb"\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}"),  # JWTs (Codex sign-in)
    re.compile(rb"-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----", re.S),
]
# JSON fields that hold sign-in material whatever its shape
FIELDS = re.compile(rb'("(?:access_token|refresh_token|id_token|oauth_token|api_key|OPENAI_API_KEY|CLAUDE_CODE_OAUTH_TOKEN)"\s*:\s*")[^"]{8,}(")')
ENV = re.compile(rb"((?:CLAUDE_CODE_OAUTH_TOKEN|ANTHROPIC_API_KEY|OPENAI_API_KEY|GITHUB_TOKEN|GH_TOKEN|COPILOT_GITHUB_TOKEN|ARTEX_MCP_TOKEN)=)[^\s\"'\\]{8,}")
MASK = b"[REDACTED]"
LIMIT = 50 << 20


def scrub(data):
    n = 0
    for rx in PATTERNS:
        data, k = rx.subn(MASK, data)
        n += k
    data, k = FIELDS.subn(rb"\1" + MASK + rb"\2", data)
    n += k
    data, k = ENV.subn(rb"\1" + MASK, data)
    return data, n + k


def main(root):
    total = files = 0
    for d, _, names in os.walk(root):
        for name in names:
            p = os.path.join(d, name)
            if os.path.islink(p) or not os.path.isfile(p) or os.path.getsize(p) > LIMIT:
                continue
            with open(p, "rb") as f:
                data = f.read()
            if b"\0" in data[:8192]:  # binary
                continue
            new, n = scrub(data)
            if n:
                with open(p, "wb") as f:
                    f.write(new)
                total += n
                files += 1
    print("scrub: %d secret value(s) blanked in %d file(s)" % (total, files))


if __name__ == "__main__":
    if len(sys.argv) != 2 or not os.path.isdir(sys.argv[1]):
        sys.exit("usage: scrub_secrets.py <folder>")
    main(sys.argv[1])
