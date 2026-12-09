# Local test server: Ubuntu 24.04 with systemd, so KitePanel runs exactly as on a VPS
# (nginx, PHP, MySQL, website users, cron, terminal). Used by scripts/dev-server.sh.
FROM ubuntu:24.04

ENV container=docker DEBIAN_FRONTEND=noninteractive LANG=C.UTF-8

RUN apt-get update \
 && apt-get install -y --no-install-recommends systemd systemd-sysv dbus ca-certificates curl tar iproute2 sudo cron \
      iptables procps less nano \
 && apt-get clean && rm -rf /var/lib/apt/lists/* \
 # Units that make no sense (or hang) in a container.
 && systemctl mask systemd-udevd.service systemd-udevd-kernel.socket systemd-udevd-control.socket \
      getty.target console-getty.service systemd-firstboot.service systemd-remount-fs.service \
      systemd-modules-load.service sys-kernel-config.mount sys-kernel-debug.mount sys-kernel-tracing.mount \
 && systemctl enable cron

STOPSIGNAL SIGRTMIN+3
CMD ["/lib/systemd/systemd"]
