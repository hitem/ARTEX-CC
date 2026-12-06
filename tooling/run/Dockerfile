# Run box (fork addition, tooling/run): the disposable container for one test run.
# Same tools as the shared runner (it builds on artex-cc:local), plus a writable place for
# tools installed during the run (/opt/tools) and install-tool. Started and deleted by
# tooling/run/run.sh; never part of the compose stack. Everything installed here is gone when
# the run's container is deleted.
FROM artex-cc:local
USER root
RUN set -eux; \
    apk add --no-cache git unzip tar; \
    mkdir -p /opt/tools/bin /opt/run /work /home/runner /var/log/artex-run; \
    chown 10002:10002 /work /home/runner; chmod 700 /home/runner; \
    chmod 755 /opt/tools /opt/tools/bin /var/log/artex-run
COPY install-tool.py run-init.sh /opt/run/
RUN chmod 755 /opt/run/install-tool.py /opt/run/run-init.sh
ENV PATH=/opt/runner/bin:/opt/tools/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    HOME=/home/runner
WORKDIR /work
USER 10002:10002
ENTRYPOINT ["/opt/run/run-init.sh"]
