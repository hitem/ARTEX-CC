# ARTEX launcher (fork addition, tooling/launcher): the only container with Docker access. It
# starts and stops run boxes for runs asked for in the browser, with tooling/run/run.sh.
# Enabled with the compose profile "launcher" (docker-compose.runner.yml). Build context: tooling/.
FROM docker:cli
RUN apk add --no-cache bash coreutils curl python3 findutils grep sed tar util-linux
COPY launcher/launcher.py /opt/launcher/launcher.py
ENTRYPOINT ["python3", "-I", "/opt/launcher/launcher.py"]
