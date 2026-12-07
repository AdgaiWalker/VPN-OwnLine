"""Linux SSH adapter: secrets stay in anonymous memory, outside argv and env."""
import json, os, subprocess, sys


def run(job, arguments, runner=subprocess.call, memory_file=None):
    memory_file = memory_file or getattr(os, "memfd_create", None)
    if memory_file is None:
        raise RuntimeError("Linux anonymous memory files are required")
    descriptors = []

    def anon(name, value):
        fd = memory_file(name)
        descriptors.append(fd)
        os.fchmod(fd, 0o600)
        os.write(fd, value.encode())
        os.lseek(fd, 0, os.SEEK_SET)
        return fd

    try:
        host, user, port = job["ip"], job["user"], int(job.get("ssh_port") or 22)
        label = host if port == 22 else f"[{host}]:{port}"
        path = lambda fd: f"/proc/{os.getpid()}/fd/{fd}"
        known = anon("ownline-host", f"{label} {job['host_key_type']} {job['host_key']}\n")
        cmd = ["ssh", "-p", str(port), "-o", "StrictHostKeyChecking=yes", "-o", "GlobalKnownHostsFile=/dev/null",
               "-o", "UserKnownHostsFile=" + path(known), "-o", "ConnectTimeout=20", "-o", "ServerAliveInterval=10",
               "-o", "ServerAliveCountMax=3", "-o", "NumberOfPasswordPrompts=1"]
        if job.get("private_key"):
            cmd += ["-i", path(anon("ownline-key", job["private_key"].rstrip("\n") + "\n")), "-o", "IdentitiesOnly=yes"]
            phrase = job.get("passphrase") or ""
            if not phrase:
                cmd += ["-o", "BatchMode=yes"]
        else:
            phrase = job.get("password") or ""
        inherited = []
        if phrase:
            auth_fd = anon("ownline-auth", phrase + "\n")
            inherited.append(auth_fd)
            cmd = ["sshpass", "-d", str(auth_fd)] + (["-P", "Enter passphrase"] if job.get("private_key") else []) + cmd
        return runner(cmd + [f"{user}@{host}"] + list(arguments), pass_fds=tuple(inherited))
    finally:
        for fd in descriptors:
            os.close(fd)


if __name__ == "__main__":
    try:
        with os.fdopen(int(sys.argv[1]), "r") as source:
            payload = source.read(150001)
        if len(payload.encode()) > 150000:
            raise ValueError("input too large")
        raise SystemExit(run(json.loads(payload), sys.argv[2:]))
    except (OSError, ValueError, KeyError, RuntimeError):
        print("安全 SSH 连接未完成", file=sys.stderr)
        raise SystemExit(2)
