"""Issue a private, disposable server PKI for the local Compose stack."""

import errno
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile


SERVICES = ("api", "analytics", "conference-mock")


def openssl(*args):
    subprocess.run(["openssl", *args], check=True, stdout=subprocess.DEVNULL)


def key(path):
    openssl("ecparam", "-name", "prime256v1", "-genkey", "-noout", "-out", path)


def issue(directory, scratch):
    # The signing key only exists in the private staging directory during issuance.
    ca_key = scratch / "ca.key"
    ca = directory / "ca.crt"
    key(ca_key)
    openssl("req", "-new", "-x509", "-sha256", "-days", "366", "-key", ca_key,
            "-subj", "/CN=Room Booking Development CA", "-out", ca,
            "-addext", "basicConstraints=critical,CA:TRUE,pathlen:0",
            "-addext", "keyUsage=critical,keyCertSign,cRLSign")
    for service in SERVICES:
        leaf = directory / service
        leaf.mkdir()
        private, cert = leaf / "server.key", leaf / "server.crt"
        key(private)
        request = scratch / "server.csr"
        openssl("req", "-new", "-sha256", "-key", private, "-subj", "/CN=" + service, "-out", request)
        names = "DNS:" + service
        if service in ("api", "analytics"):
            names += ",DNS:localhost,IP:127.0.0.1"
        extensions = scratch / "server.ext"
        extensions.write_text("basicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature\n"
                              "extendedKeyUsage=serverAuth\nsubjectAltName=" + names + "\n")
        openssl("x509", "-req", "-sha256", "-days", "365", "-in", request, "-CA", ca, "-CAkey", ca_key,
                "-set_serial", "0x" + secrets.token_hex(16), "-extfile", extensions, "-out", cert)
        # Compose bind-mounts individual files for non-root UIDs. Directory 0700 protects host copies.
        private.chmod(0o444)
        cert.chmod(0o444)
    ca.chmod(0o444)


def main():
    directory = Path(sys.argv[1] if len(sys.argv) > 1 else "secrets/tls")
    os.umask(0o077)
    directory.parent.mkdir(parents=True, exist_ok=True)
    if not directory.exists():
        with tempfile.TemporaryDirectory(dir=directory.parent, prefix=".issue-tls-") as work:
            scratch = Path(work)
            staged = scratch / "tls"
            staged.mkdir()
            issue(staged, scratch)
            try:
                staged.rename(directory)
            except OSError as err:
                # A concurrent make env may have already published a complete PKI.
                if err.errno not in (errno.ENOTEMPTY, errno.EEXIST):
                    raise
    for service in SERVICES:
        if not (directory / service / "server.key").is_file():
            raise SystemExit(f"Missing TLS private key for {service} in {directory}")
        openssl("verify", "-purpose", "sslserver", "-CAfile", directory / "ca.crt", directory / service / "server.crt")


if __name__ == "__main__":
    main()
