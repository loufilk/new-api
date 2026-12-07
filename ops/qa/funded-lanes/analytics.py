#!/usr/bin/env python3
"""Owned pinned-TLS ClickHouse setup/readback and independent PG consumer identities."""
import argparse
import hashlib
import http.client
import os
from pathlib import Path
import re
import secrets
import ssl
import subprocess
import time
from urllib.parse import urlsplit, urlunsplit
from xml.sax.saxutils import escape

from common import EvidenceWriter, read_json, require, sha256, strict_json, write_json


def fixture_namespace(fixture_id):
    require(isinstance(fixture_id, str) and re.fullmatch(r"[0-9a-f]{12}", fixture_id),
            "analytical namespace requires the exact owned fixture ID")
    return "fundedqa_" + fixture_id


def query(root, sql, user="reader", allow_error=False):
    config = read_json(root / "analytics" / "private.json")
    endpoint = urlsplit(config["endpoint"])
    context = ssl.create_default_context(cafile=root / "analytics" / "tls" / "ca.pem")
    connection = http.client.HTTPSConnection("127.0.0.1", endpoint.port, context=context, timeout=45)
    try:
        connection.connect()
        require(hashlib.sha256(connection.sock.getpeercert(binary_form=True)).hexdigest() == config["leaf_sha256"],
                "actual ClickHouse leaf certificate differs from owned pin")
        connection.request("POST", "/?wait_end_of_query=1&output_format_json_quote_64bit_integers=0", body=sql.encode(),
            headers={"X-ClickHouse-User": config["users"][user], "X-ClickHouse-Key": config["passwords"][user]})
        response = connection.getresponse()
        body = response.read(256 * 1024 ** 2 + 1)
        require(len(body) <= 256 * 1024 ** 2, "ClickHouse raw evidence exceeds the bounded byte budget")
        require(allow_error or response.status == 200, "owned ClickHouse query failed: HTTP " + str(response.status))
        return response.status, body.decode()
    finally:
        connection.close()


def prepare(args):
    infra = read_json(args.infra)
    root = Path(infra["root"])
    require(infra["synthetic_only"] is True, "owned fixture required")
    namespace = fixture_namespace(infra["fixture_id"])
    directory = root / "analytics"
    directory.mkdir(mode=0o700)
    for name in ("data", "tmp", "access", "tls"):
        (directory / name).mkdir(mode=0o700)
    passwords = {name: secrets.token_hex(24) for name in ("admin", "writer", "reader", "projector", "exporter")}
    tls = directory / "tls"
    (tls / "leaf.ext").write_text("subjectAltName=IP:127.0.0.1\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n")
    commands = [
        ["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=fundedqa-owned-ca", "-keyout", str(tls / "ca.key"), "-out", str(tls / "ca.pem")],
        ["openssl", "req", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=127.0.0.1", "-keyout", str(tls / "leaf.key"), "-out", str(tls / "leaf.csr")],
        ["openssl", "x509", "-req", "-days", "2", "-in", str(tls / "leaf.csr"), "-CA", str(tls / "ca.pem"), "-CAkey", str(tls / "ca.key"), "-CAcreateserial", "-extfile", str(tls / "leaf.ext"), "-out", str(tls / "leaf.pem")],
    ]
    with (directory / "tls-generation.log").open("wb") as output:
        for command in commands:
            subprocess.run(command, check=True, timeout=30, stdout=output, stderr=output)
    pin = hashlib.sha256(ssl.PEM_cert_to_DER_cert((tls / "leaf.pem").read_text())).hexdigest()
    endpoint = "https://127.0.0.1:" + str(args.port)
    private = {"endpoint": endpoint, "leaf_sha256": pin, "passwords": passwords,
        "users": {"admin": "default", "reader": "fundedqa_reader", "writer": "fundedqa_writer"}}
    write_json(directory / "private.json", private)
    p = lambda name: escape(str(directory / name))
    config = f"""<clickhouse>
 <logger><level>warning</level><log>{p('server.log')}</log><errorlog>{p('error.log')}</errorlog><console>false</console><size>10M</size><count>2</count></logger>
 <https_port>{args.port}</https_port><listen_host>127.0.0.1</listen_host>
 <path>{p('data')}/</path><tmp_path>{p('tmp')}/</tmp_path><access_control_path>{p('access')}/</access_control_path>
 <openSSL><server><certificateFile>{p('tls/leaf.pem')}</certificateFile><privateKeyFile>{p('tls/leaf.key')}</privateKeyFile><caConfig>{p('tls/ca.pem')}</caConfig><verificationMode>none</verificationMode><cacheSessions>true</cacheSessions></server></openSSL>
 <max_server_memory_usage>1073741824</max_server_memory_usage><max_thread_pool_size>128</max_thread_pool_size>
 <background_schedule_pool_size>4</background_schedule_pool_size><background_pool_size>16</background_pool_size>
 <background_fetches_pool_size>4</background_fetches_pool_size><background_move_pool_size>4</background_move_pool_size>
 <background_message_broker_schedule_pool_size>4</background_message_broker_schedule_pool_size><background_distributed_schedule_pool_size>4</background_distributed_schedule_pool_size>
 <profiles><default><max_memory_usage>268435456</max_memory_usage><max_threads>2</max_threads></default></profiles>
 <users><default><password_sha256_hex>{hashlib.sha256(passwords['admin'].encode()).hexdigest()}</password_sha256_hex><networks><ip>127.0.0.1</ip></networks><profile>default</profile><quota>default</quota><access_management>1</access_management></default></users>
 <quotas><default><interval><duration>3600</duration><queries>0</queries><errors>0</errors><result_rows>0</result_rows><read_rows>0</read_rows><execution_time>0</execution_time></interval></default></quotas>
</clickhouse>"""
    (directory / "config.xml").write_text(config)
    (directory / "config.xml").chmod(0o600)
    env = {**os.environ, "LD_LIBRARY_PATH": infra["pg_lib_dir"]}
    sql = ""
    for role, password in (("funded_projection", passwords["projector"]), ("funded_exporter", passwords["exporter"])):
        sql += "CREATE ROLE " + role + " LOGIN NOSUPERUSER NOINHERIT NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 2 PASSWORD '" + password + "';"
    sql += """GRANT CONNECT ON DATABASE funded_lanes TO funded_projection,funded_exporter;
      GRANT USAGE ON SCHEMA public TO funded_projection,funded_exporter;
      REVOKE ALL ON billing_projection_events,billing_projection_applied,billing_projection_buckets,billing_projection_sinks,billing_projection_deliveries FROM funded_runtime;
      GRANT SELECT,INSERT ON billing_projection_events TO funded_runtime;
      GRANT SELECT,UPDATE ON billing_projection_events TO funded_projection;
      GRANT SELECT,INSERT ON billing_projection_applied TO funded_projection;
      GRANT SELECT,INSERT,UPDATE ON billing_projection_buckets TO funded_projection;
      GRANT SELECT ON billing_projection_events TO funded_exporter;
      GRANT SELECT,INSERT ON billing_projection_sinks TO funded_exporter;
      GRANT SELECT,INSERT,UPDATE ON billing_projection_deliveries TO funded_exporter;"""
    result = subprocess.run([str(Path(infra["pg_bin_dir"]) / "psql"), infra["pg_dsn"], "-Xq", "-v", "ON_ERROR_STOP=1", "-c", sql],
        env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, timeout=15)
    require(result.returncode == 0, "independent analytical PG role setup failed")
    u = urlsplit(infra["pg_dsn"])
    def dsn(login, password, app):
        return urlunsplit((u.scheme, login + ":" + password + "@127.0.0.1:" + str(u.port), u.path,
                          "sslmode=disable&application_name=" + app, ""))
    write_json(directory / "projector-env.private.json", {"SQL_DSN": dsn("funded_projection", passwords["projector"], "fundedqa-projector")})
    write_json(directory / "exporter-env.private.json", {"BILLING_EXPORT_APPROVED": "true",
        "BILLING_EXPORT_PG_DSN": dsn("funded_exporter", passwords["exporter"], "fundedqa-exporter"),
        "BILLING_EXPORT_CH_ENDPOINT": endpoint, "BILLING_EXPORT_CH_ALLOWED_HOST": "127.0.0.1", "BILLING_EXPORT_CH_DATABASE": "newapi_analytics",
        "BILLING_EXPORT_CH_TABLE": "billing_events", "BILLING_EXPORT_NAMESPACE": namespace, "BILLING_EXPORT_CH_USER": "fundedqa_writer",
        "BILLING_EXPORT_CH_PASSWORD": passwords["writer"], "BILLING_EXPORT_CH_QA_CA_FILE": str(tls / "ca.pem"), "BILLING_EXPORT_CH_QA_LEAF_SHA256": pin})
    write_json(root / "analytics-context.json", {"schema": "funded-lanes-analytics-v1", "fixture_id": infra["fixture_id"],
        "pg_identity": infra["pg_identity"], "endpoint": endpoint, "database": "newapi_analytics", "table": "billing_events",
        "namespace": namespace, "sink_id": "fundedqa", "leaf_sha256": pin, "ca_sha256": sha256(tls / "ca.pem"),
        "ddl_sha256": sha256(args.source_root / "ops/upgrade/data/clickhouse-projection.sql")})


def ready(root):
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline:
        try:
            _, body = query(root, "SELECT version()", "admin")
            require(body.strip() == "26.11.12.3", "unexpected actual ClickHouse version")
            return
        except (OSError, http.client.HTTPException):
            time.sleep(.2)
    raise TimeoutError("owned ClickHouse TLS readiness deadline")


def initialize(args):
    root = args.root
    ready(root)
    private = read_json(root / "analytics" / "private.json")
    ddl = (args.source_root / "ops/upgrade/data/clickhouse-projection.sql").read_text()
    ddl = "\n".join(line for line in ddl.splitlines() if not line.lstrip().startswith("--"))
    for statement in ddl.split(";"):
        if statement.strip():
            query(root, statement.strip(), "admin")
    for key in ("writer", "reader"):
        query(root, "CREATE USER " + private["users"][key] + " IDENTIFIED WITH sha256_password BY '" + private["passwords"][key] + "' HOST IP '127.0.0.1'", "admin")
    query(root, "GRANT INSERT ON newapi_analytics.billing_events TO fundedqa_writer", "admin")
    for table in ("billing_events", "billing_events_current", "billing_event_conflicts", "billing_daily"):
        query(root, "GRANT SELECT ON newapi_analytics." + table + " TO fundedqa_reader", "admin")
    query(root, "ALTER USER fundedqa_reader SETTINGS readonly=1", "admin")
    writer_status, writer_body = query(root, "SELECT count() FROM newapi_analytics.billing_events", "writer", True)
    reader_status, reader_body = query(root, "INSERT INTO newapi_analytics.billing_events SELECT * FROM newapi_analytics.billing_events WHERE 0", "reader", True)
    require(writer_status != 200 and "ACCESS_DENIED" in writer_body and reader_status != 200
            and any(code in reader_body for code in ("ACCESS_DENIED", "READONLY")), "ClickHouse consumers have unexpected authority")
    write_json(root / "analytics" / "access.json", {"writer_select_status": writer_status, "writer_select_error": writer_body,
        "reader_insert_status": reader_status, "reader_insert_error": reader_body})


def export_rows(root):
    context = read_json(root / "analytics-context.json")
    for name, table in (("ch-raw", "billing_events"), ("ch-current", "billing_events_current"), ("ch-conflicts", "billing_event_conflicts")):
        _, body = query(root, "SELECT * FROM newapi_analytics." + table + " WHERE namespace='" + context["namespace"] + "' ORDER BY request_id FORMAT JSONEachRow")
        writer = EvidenceWriter(root / "financial" / (name + ".jsonl.gz"))
        try:
            for line in body.splitlines():
                if line.strip():
                    writer.emit(strict_json(line))
        finally:
            writer.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    first = sub.add_parser("prepare")
    first.add_argument("--infra", type=Path, required=True)
    first.add_argument("--source-root", type=Path, required=True)
    first.add_argument("--port", type=int, required=True)
    for name in ("ready", "initialize", "export"):
        command = sub.add_parser(name)
        command.add_argument("--root", type=Path, required=True)
        if name == "initialize":
            command.add_argument("--source-root", type=Path, required=True)
    args = parser.parse_args()
    if args.action == "prepare":
        prepare(args)
    elif args.action == "ready":
        ready(args.root)
    elif args.action == "initialize":
        initialize(args)
    else:
        export_rows(args.root)


if __name__ == "__main__":
    main()
