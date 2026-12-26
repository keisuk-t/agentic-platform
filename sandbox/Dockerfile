# Sandbox image for the agent's run_python tool: python3 + the OpenSandbox
# execd binaries (same layout the execd-installer init container produces).
FROM opensandbox/execd:release-1.3.1 AS execd
FROM python:3.13-slim

COPY --from=execd /execd /opt/opensandbox/execd
COPY --from=execd /bootstrap.sh /opt/opensandbox/bootstrap.sh
COPY --from=execd /usr/local/bin/bwrap /opt/opensandbox/bwrap
COPY --from=execd /usr/local/libexec/opensandbox-session-gate /opt/opensandbox/opensandbox-session-gate
COPY --from=execd /usr/local/libexec/opensandbox-launcher /opt/opensandbox/opensandbox-launcher
