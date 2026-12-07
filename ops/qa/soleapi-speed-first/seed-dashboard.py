#!/usr/bin/env python3
"""Create scoped dashboard credentials only in the owned loopback QA fixture."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import time

DSN = "postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable"


def quote(value):
    return "'" + str(value).replace("'", "''") + "'"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pg-bin", required=True, type=Path)
    parser.add_argument("--fixture", required=True, type=Path)
    args = parser.parse_args()
    fixture = json.loads(args.fixture.read_text())
    if (fixture.get("synthetic_only") is not True or fixture.get("base_url") != "http://127.0.0.1:56563"
            or fixture["keys"]["hot"]["user_id"] != 5301 or fixture["keys"]["control"]["user_id"] != 5302):
        raise SystemExit("Requires the exact disposable coreupgrade fixture")
    if "dashboard" in fixture:
        raise SystemExit("Dashboard fixture credentials already exist; preserve them")
    now = int(time.time())
    dashboard = {}
    sql = ["BEGIN;", "DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM users WHERE id=5302 AND username='coreqa_control' AND role=1 AND status=1) THEN RAISE EXCEPTION 'QA owner missing'; END IF; END $$;",
           "INSERT INTO users (id,username,password,display_name,role,status,quota,quota_paid,used_quota,request_count,\"group\",auth_version,aff_code,setting,email,created_at) SELECT 5303,'coreqa_admin',password,'Synthetic admin',10,1,1000000000,1000000000,0,0,'default',1,'coreqa_admin',setting,''," + str(now) + " FROM users WHERE id=5302;"]
    for index, (name, user_id, grants) in enumerate((("control", 5302, ["usage:read"]), ("admin", 5303, ["log:read", "billing:read"]))):
        token = "nap_" + secrets.token_hex(32)
        digest = hashlib.sha256(token.encode()).hexdigest()
        scopes = json.dumps(grants, separators=(",", ":"))
        expires = now + 6 * 3600
        sql.append("INSERT INTO user_access_tokens (id,user_id,name,token_hash,token_hint,scopes,expires_at,last_used_at,last_used_ip,created_at) VALUES (" + ",".join(quote(x) for x in (5601 + index, user_id, "coreqa_" + name, digest, token[-4:], scopes, expires, 0, "", now)) + ");")
        dashboard[name] = {"user_id": user_id, "token": token, "scopes": grants, "expires_at": expires}
    sql.append("COMMIT;")
    env = {key: val for key, val in os.environ.items() if not key.startswith("PG")}
    env.update(PGCONNECT_TIMEOUT="3", PGPASSFILE="/dev/null", PGSERVICEFILE="/dev/null")
    result = subprocess.run([str(args.pg_bin / "psql"), DSN, "-Xq", "-v", "ON_ERROR_STOP=1"],
                            input="\n".join(sql), text=True, capture_output=True, env=env)
    if result.returncode:
        # Never echo SQL or credential-bearing error detail.
        raise SystemExit("Isolated dashboard seed transaction failed")
    fixture["dashboard"] = dashboard
    descriptor = os.open(args.fixture, os.O_WRONLY | os.O_TRUNC, 0o600)
    os.fchmod(descriptor, 0o600)
    with os.fdopen(descriptor, "w") as output:
        json.dump(fixture, output, separators=(",", ":"))
        output.write("\n")
    print("Created ordinary-user usage:read and admin log:read+billing:read synthetic PATs")


if __name__ == "__main__":
    main()
