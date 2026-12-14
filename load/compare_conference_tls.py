"""Compare internal TLS on identical images in a disposable, loopback-only Compose project."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import uuid

ROOT = Path(__file__).resolve().parents[1]
BASE = ROOT / "docker-compose.yml"
APP = ("keys", "api", "web", "conference-mock")


def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--samples", type=int, default=48)
    args = parser.parse_args()
    if args.samples < 1:
        parser.error("--samples must be positive")
    docker = ["docker", "compose", "-f", str(BASE)]
    source_images = {}
    isolation = ["services:"]
    for service in APP:
        container = output(*docker, "ps", "-aq", service)
        if not container:
            parser.error(f"start the TLS Compose stack first: missing {service}")
        tag, running_digest = output("docker", "inspect", "--format", "{{.Config.Image}} {{.Image}}", container).split()
        digest = output("docker", "image", "inspect", "--format", "{{.Id}}", tag)
        if service != "keys" and digest != running_digest:
            parser.error(f"recreate {service} with its current image first")
        source_images[service] = digest
        isolation += [f"  {service}:", f"    image: {json.dumps(tag)}"]
        if service in ("api", "web"):
            port = 8080 if service == "api" else 8083
            isolation.append(f'    ports: !override ["127.0.0.1::{port}"]')
    data = {"source_images": source_images, "runs": []}
    with tempfile.TemporaryDirectory() as work:
        isolated, clear = Path(work) / "isolated.yml", Path(work) / "clear.yml"
        isolated.write_text("\n".join(isolation) + "\n")
        clear.write_text("""services:
  conference-mock:
    environment: {SERVICE_TLS_CERT_FILE: "", SERVICE_TLS_KEY_FILE: ""}
  api:
    environment:
      SERVICE_TLS_CERT_FILE: ""
      SERVICE_TLS_KEY_FILE: ""
      CONFERENCE_URL: grpc://conference-mock:8085
    healthcheck:
      test: ["CMD", "curl", "--fail", "--silent", "http://127.0.0.1:8080/_info"]
  web:
    environment:
      BOOKING_URL: http://api:8080
      ANALYTICS_URL: http://analytics:8081
""")
        project = "room-tls-probe-" + uuid.uuid4().hex[:12]
        bench = [*docker, "-p", project, "-f", str(isolated)]
        try:
            for tls in (False, True, True, False, True, False, False, True):
                compose = bench if tls else [*bench, "-f", str(clear)]
                subprocess.run([*compose, "up", "-d", "--wait", "--pull", "never", "--no-build", "web"],
                               check=True, cwd=ROOT)
                for service in APP:
                    instance = output(*compose, "ps", "-aq", service)
                    if output("docker", "inspect", "--format", "{{.Image}}", instance) != source_images[service]:
                        raise RuntimeError(f"image changed for {service}")
                scheme = "https" if tls else "http"
                rpc = "grpcs" if tls else "grpc"
                check = {"web": {"BOOKING_URL": scheme + "://api:8080", "ANALYTICS_URL": scheme + "://analytics:8081"},
                         "api": {"CONFERENCE_URL": rpc + "://conference-mock:8085", "CONFERENCE_WAIT_MODE": "signal",
                                 "CONFERENCE_POLL_INTERVAL": "500ms"}}
                for service, config in check.items():
                    actual = output(*compose, "exec", "-T", service, "printenv", *config).splitlines()
                    if actual != list(config.values()):
                        raise RuntimeError(f"unexpected {service} configuration: {actual}")
                env = {**os.environ, "PYTHONDONTWRITEBYTECODE": "1", "SSL_CERT_FILE": str(ROOT / "secrets/tls/ca.crt"),
                       "BOOKING_URL": scheme + "://" + output(*compose, "port", "api", "8080"),
                       "WEB_URL": "http://" + output(*compose, "port", "web", "8083")}
                result = subprocess.check_output([sys.executable, str(ROOT / "load/conference_link_latency.py"),
                                                  "--mode", rpc, "--samples", str(args.samples), "--poll-ms", "2"],
                                                 env=env, text=True)
                data["runs"].append(json.loads(result))
                args.output.write_text(json.dumps(data, indent=2) + "\n")
        finally:
            # Only resources owned by this invocation's fresh Compose project.
            subprocess.run([*bench, "down", "--volumes"], check=True, cwd=ROOT)


if __name__ == "__main__":
    main()
