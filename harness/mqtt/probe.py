"""Private, synthetic QoS 1 observations. Publish only the runner's verdicts."""
import socket
import ssl
import sys
import time

import paho.mqtt.client as mqtt


def require(result):
    if not result:
        raise RuntimeError("unexpected MQTT result")


class Peer(mqtt.Client):
    def __init__(self, identity, client_id, resume=False, *, clean=False):
        super().__init__(mqtt.CallbackAPIVersion.VERSION2, client_id,
                         clean_session=None if v5 else clean or identity != "probe",
                         protocol=mqtt.MQTTv5 if v5 else mqtt.MQTTv311,
                         manual_ack=True)
        self.identity = identity
        self.tls_set("ca.crt", f"{identity}.crt", f"{identity}.key")
        options = {}
        if v5:
            props = mqtt.Properties(mqtt.PacketTypes.CONNECT)
            props.SessionExpiryInterval = 0 if clean else 600
            options = dict(clean_start=clean or identity != "probe", properties=props)
        self.connected = None
        self.messages = []
        self.connect(address, 8883, **options)
        self.until(lambda: self.connected is not None)
        require(self.connected == resume)

    def until(self, condition):
        deadline = time.monotonic() + 5
        while not condition():
            require(time.monotonic() < deadline and self.loop(0.25) == mqtt.MQTT_ERR_SUCCESS)

    def on_connect(self, client, userdata, flags, reason, properties):
        require(not reason.is_failure)
        self.connected = flags.session_present

    def on_message(self, client, userdata, message):
        self.messages.append(message)

    def on_subscribe(self, client, userdata, mid, reasons, properties):
        self.grants = [reason.value for reason in reasons]

    def listen(self, topic):
        self.grants = None
        require(self.subscribe(topic, 1)[0] == mqtt.MQTT_ERR_SUCCESS)
        self.until(lambda: self.grants is not None)
        require(self.grants == [1])

    def on_publish(self, client, userdata, mid, reason, properties):
        self.result = reason.value

    def send(self, topic, body, forbidden=False, *, retain=False):
        self.result = None
        require(self.publish(topic, body, 1, retain=retain).rc == mqtt.MQTT_ERR_SUCCESS)
        self.until(lambda: self.result is not None)
        require(self.result == (135 if forbidden and v5 else 0))

    def receive(self, topic, body, duplicate=False, acknowledge=True, *, qos=1, retained=False):
        self.until(lambda: self.messages)
        message = self.messages.pop(0)
        require((message.topic, message.payload, message.qos) == (topic, body, qos))
        require(message.dup == duplicate and message.retain == retained)
        if acknowledge and qos == 1:
            require(self.ack(message.mid, 1) == mqtt.MQTT_ERR_SUCCESS)


def deny_tls(case):
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.minimum_version = ssl.TLSVersion.TLSv1_3
    if case != "untrusted-server":
        context.load_verify_locations("ca.crt")
    if case != "anonymous":
        name = "stranger" if case == "untrusted-client" else "alpha"
        context.load_cert_chain(f"{name}.crt", f"{name}.key")
    with socket.create_connection((address, 8883), timeout=3) as raw:
        try:
            with context.wrap_socket(raw, server_hostname=address) as secured:
                secured.recv(1)
        except ssl.SSLCertVerificationError as error:
            require(case == "untrusted-server" and error.verify_code in (19, 20))
        except ssl.SSLError as error:
            require(error.reason == {
                "anonymous": "TLSV13_ALERT_CERTIFICATE_REQUIRED",
                "untrusted-client": "TLSV1_ALERT_UNKNOWN_CA",
            }[case])
        else:
            raise RuntimeError("expected TLS rejection")


def exercise():
    for case in ("anonymous", "untrusted-server", "untrusted-client"):
        deny_tls(case)
    probe = Peer("probe", "probe")
    probe.listen("lab/alpha/data")
    probe.listen("lab/beta/data")
    alpha = Peer("alpha", "alpha")
    # Claim the other device's client ID. Both sessions must stay independent.
    beta = Peer("beta", "alpha")
    for device in (alpha, beta):
        device.listen("lab/alpha/receipt")
        device.listen("lab/beta/receipt")
    # Ordered positive controls expose leaked messages without timeout verdicts.
    for device, other in ((alpha, beta), (beta, alpha)):
        own = f"lab/{device.identity}"
        foreign = f"lab/{other.identity}"
        device.send(f"{foreign}/data", b"forbidden", forbidden=True)
        device.send(f"{own}/data", b"allowed")
        probe.receive(f"{own}/data", b"allowed")
        probe.send(f"{foreign}/receipt", b"private")
        probe.send(f"{own}/receipt", b"control")
        other.receive(f"{foreign}/receipt", b"private")
        device.receive(f"{own}/receipt", b"control")
    alpha.send("lab/alpha/data", b"inflight")
    probe.receive("lab/alpha/data", b"inflight", acknowledge=False)
    probe.socket().shutdown(socket.SHUT_RDWR)
    require(alpha.disconnect() == beta.disconnect() == mqtt.MQTT_ERR_SUCCESS)
    print(f"MQTT {version} before complete")


def enqueue():
    alpha = Peer("alpha", "alpha")
    alpha.send("lab/alpha/data", b"offline")
    require(alpha.disconnect() == mqtt.MQTT_ERR_SUCCESS)
    print(f"MQTT {version} offline complete")


def recover():
    probe = Peer("probe", "probe", resume=True)
    probe.receive("lab/alpha/data", b"inflight", duplicate=True)
    probe.receive("lab/alpha/data", b"offline")
    require(probe.disconnect() == mqtt.MQTT_ERR_SUCCESS)
    print(f"MQTT {version} after complete")


if __name__ == "__main__":
    address, version, phase = sys.argv[1:]
    v5 = version == "5.0"
    {"before": exercise, "offline": enqueue, "after": recover}[phase]()
