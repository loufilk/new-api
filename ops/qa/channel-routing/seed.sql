\set ON_ERROR_STOP on
BEGIN;
DO $guard$
BEGIN
    IF current_database() <> 'coreupgrade' OR inet_server_addr() IS DISTINCT FROM inet '127.0.0.1'
       OR (SELECT count(*) FROM channels) <> 1
       OR NOT EXISTS (SELECT 1 FROM channels WHERE id=5501 AND key='synthetic-mock-no-provider')
    THEN RAISE EXCEPTION 'requires a fresh core-upgrade loopback fixture';
    END IF;
END;
$guard$;
INSERT INTO channels(id,name,type,status,key,models,"group",base_url,priority,weight)
SELECT 6000+i,'route-'||i,type,status,key,models,"group",base_url,i%4,i%7
FROM channels CROSS JOIN generate_series(1,511) i WHERE id=5501;
INSERT INTO abilities("group",model,channel_id,enabled,priority,weight)
SELECT "group",models,id,true,priority,weight FROM channels WHERE id BETWEEN 6001 AND 6511;
ANALYZE channels;
ANALYZE abilities;
COMMIT;
