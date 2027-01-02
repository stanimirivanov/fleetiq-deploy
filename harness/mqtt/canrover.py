"""Synthetic CANRover observations in a dedicated disposable broker."""
from hashlib import sha256
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import probe
from probe import Peer, require

DEVICE = "CR1-000017"
PREFIX = f"fms/v1/demo/dev/{DEVICE}/"
ACK = PREFIX + "ack"
INPUTS = ("status", "meta", "tlm/live", "tlm/hist", "evt", "alm", "diag", "recover")


def foreign_topics(topic):
    return (topic.replace(DEVICE, "OTHER"), topic.replace("/demo/", "/other/"))


def configure():
    config = Path(__file__).with_name("mosquitto.conf").read_text()
    for before, after in (
        ("retain_available false", "retain_available true\nmax_qos 1"),
        ("max_packet_size 65536", "max_packet_size 16489"),
        ("acl_file /lab/acl", "plugin /usr/lib/mosquitto_dynamic_security.so\n"
                              "plugin_opt_config_file /lab/acl"),
    ):
        require(config.splitlines().count(before) == 1)
        config = config.replace(before, after)
    with open("mosquitto.conf", "x") as output:
        output.write(config)
    policy = dict(defaultACLAccess=dict(publishClientSend=False, publishClientReceive=False,
                                        subscribe=False, unsubscribe=False), clients=[], roles=[])
    topics = [PREFIX + name for name in INPUTS]
    controls = foreign_topics(ACK) + foreign_topics(PREFIX + "evt")
    for user, writes, reads in ((DEVICE, topics, [ACK]), ("probe", [ACK], topics),
                                ("witness", controls, controls)):
        policy["clients"].append(dict(username=user, clientid=user, roles=[dict(rolename=user)]))
        rights = [dict(acltype=kind, topic=topic, allow=True)
                  for kind, allowed in (("publishClientSend", writes), ("subscribeLiteral", reads),
                                        ("publishClientReceive", reads)) for topic in allowed]
        policy["roles"].append(dict(rolename=user, acls=rights))
    with open("acl", "x") as output:
        json.dump(policy, output)


def vectors():
    raw = Path(__file__).with_name("canrover-vectors.json").read_bytes()
    require(sha256(raw).hexdigest() == "4b20ed48d4de6b1a72b4d69ae1b3dfe8d080277ab05e55a6711a9b9dccaee3fe")
    return {name: bytes.fromhex(value) for name, value in json.loads(raw).items()}


def denied(peer, topic):
    peer.grants = None
    require(peer.subscribe(topic, 1)[0] == 0)
    peer.until(lambda: peer.grants is not None)
    require(peer.grants == [135 if probe.v5 else 128])


def exercise():
    data = vectors()
    device = Peer(DEVICE, DEVICE, clean=True)
    device.listen(ACK)
    observer = Peer("probe", "probe", clean=True)
    for name in INPUTS:
        observer.listen(PREFIX + name)
    witness = Peer("witness", "witness", clean=True)
    for client, own, write in ((device, ACK, PREFIX + "evt"), (observer, PREFIX + "evt", ACK)):
        denied(client, PREFIX + "#")
        for topic in foreign_topics(own):
            denied(client, topic)
        client.send(own, b"forbidden", forbidden=True)
        denied(client, write)
        for topic in foreign_topics(write):
            witness.listen(topic)
            client.send(topic, b"forbidden", forbidden=True)
            witness.send(topic, b"control")
            witness.receive(topic, b"control")
    require(witness.disconnect() == 0)

    for name in ("meta", "status"):
        device.send(PREFIX + name, name.encode(), retain=True)
        observer.receive(PREFIX + name, name.encode())
    live = PREFIX + "tlm/live"
    require(device.publish(live, data["T2-live"], qos=0).rc == 0)
    observer.receive(live, data["T2-live"], qos=0)

    # Each send awaits PUBACK. Withhold the application receipt through a retry.
    for _ in range(2):
        device.send(PREFIX + "tlm/hist", data["T1-history"])
        observer.receive(PREFIX + "tlm/hist", data["T1-history"])
        require(not device.messages)
    observer.send(ACK, data["accepted"])
    device.receive(ACK, data["accepted"])
    for suffix, key in (("evt", "E1-boot"), ("diag", "T5-diagnostics")):
        device.send(PREFIX + suffix, data[key])
        observer.receive(PREFIX + suffix, data[key])
    observer.send(ACK, data["mixed"])
    device.receive(ACK, data["mixed"])
    for suffix in ("alm", "recover"):
        device.send(PREFIX + suffix, b"routing-control")
        observer.receive(PREFIX + suffix, b"routing-control")
    require(device.disconnect() == observer.disconnect() == 0)


def retained():
    observer = Peer("probe", "probe", clean=True)
    for name in ("meta", "status"):
        topic = PREFIX + name
        observer.listen(topic)
        observer.receive(topic, name.encode(), retained=True)
    require(observer.disconnect() == 0)


if __name__ == "__main__":
    if sys.argv[1:] == ["configure"]:
        configure()
        sys.exit(0)
    probe.address, version, phase = sys.argv[1:]
    probe.v5 = version == "5.0"
    {"fms": exercise, "retained": retained}[phase]()
    print(f"MQTT {version} {phase} complete")
