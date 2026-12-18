# Run box (fork addition, tooling/run): the disposable container for one test run.
# Same tools as the shared runner (it builds on artex-cc:local, which also carries Claude Code),
# plus a writable place for tools installed during the run (/opt/tools), install-tool, poc_check
# (runs a PoC script as attack and control and decides whether it proves the finding), and what
# an agent inside the box needs (request-install, the activity hook, its rules and settings).
# Started and deleted by tooling/run/run.sh; never part of the compose stack. Everything
# installed here is gone when the run's container is deleted.
# Build context: tooling/ (run.sh build).
FROM artex-cc:local
USER root
RUN set -eux; \
    apk add --no-cache git unzip tar; \
    mkdir -p /opt/tools/bin /opt/run /work /home/runner /var/log/artex-run/install-results /etc/artex-agent; \
    chown 10002:10002 /work /home/runner; chmod 700 /home/runner; \
    chmod 755 /opt/tools /opt/tools/bin /var/log/artex-run /var/log/artex-run/install-results; \
    chmod 755 /etc/artex-agent
COPY run/install-tool.py run/run-init.sh run/request-install run/agent-rules.md run/agent-settings.json \
     run/poc_check.py run/agent-rounds.sh artex_activity_hook.py /opt/run/
RUN chmod 755 /opt/run/install-tool.py /opt/run/run-init.sh /opt/run/request-install /opt/run/artex_activity_hook.py \
      /opt/run/poc_check.py /opt/run/agent-rounds.sh; \
    chmod 644 /opt/run/agent-rules.md /opt/run/agent-settings.json; \
    ln -s /opt/run/request-install /usr/local/bin/request-install; \
    ln -s /opt/run/poc_check.py /usr/local/bin/poc_check
ENV PATH=/opt/runner/bin:/opt/tools/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    HOME=/home/runner \
    DISABLE_AUTOUPDATER=1
WORKDIR /work
USER 10002:10002
ENTRYPOINT ["/opt/run/run-init.sh"]
