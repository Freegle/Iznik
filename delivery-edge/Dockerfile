# The public image proxy (delivery.ilovefreegle.org), with a DNS filter in front of it.
#
# The proxy fetches whatever address ?url= gives it. weserv_deny_ip refuses private addresses, but
# only when the URL holds the address itself: a name is looked up later and never checked, so a
# container's name, or any domain pointed at a private address, got straight through. dnsmasq
# answers the proxy's lookups and drops any answer that is private or loopback.
#
# Both run in one container so that neither can be restarted without the other.
FROM ghcr.io/weserv/images:5.x

RUN dnf install -y dnsmasq && dnf clean all

COPY dnsmasq.conf /etc/dnsmasq.conf
COPY start.sh /usr/local/bin/start.sh
RUN chmod +x /usr/local/bin/start.sh && dnsmasq --test

CMD ["/usr/local/bin/start.sh"]
