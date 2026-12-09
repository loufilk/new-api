\set ON_ERROR_STOP on
BEGIN;
DO $guard$
BEGIN
    IF current_database() <> 'coreupgrade' OR inet_server_addr() IS DISTINCT FROM inet '127.0.0.1'
       OR NOT EXISTS (SELECT 1 FROM users WHERE id=5301 AND username='coreqa_hot')
       OR NOT EXISTS (SELECT 1 FROM channels WHERE id=5501 AND key='synthetic-mock-no-provider')
    THEN RAISE EXCEPTION 'requires an isolated loopback core-upgrade fixture';
    END IF;
END;
$guard$;
INSERT INTO channels (id,name,type,status,key,models,"group") SELECT 6000+i,'fixture-'||i,1,1,'synthetic',(SELECT string_agg('model-'||m,',' ORDER BY m) FROM generate_series(1,:models_per_group)m),'default,g1,g2,g3,g4' FROM generate_series(1,8)i;
INSERT INTO abilities ("group",model,channel_id,enabled) SELECT g,'model-'||m,c,true FROM unnest(ARRAY['default','g1','g2','g3','g4'])g, generate_series(1,:models_per_group)m, generate_series(6001,6008)c;
INSERT INTO options(key,value) VALUES('UserUsableGroups','{"default":"Default","g1":"G1","g2":"G2","g3":"G3","g4":"G4","empty":"Empty"}'),('GroupRatio','{"default":1,"g1":1,"g2":1,"g3":1,"g4":1,"empty":1}'),('PasswordLoginEncryptionEnabled','false') ON CONFLICT(key) DO UPDATE SET value=excluded.value;
ANALYZE channels; ANALYZE abilities;
COMMIT;
