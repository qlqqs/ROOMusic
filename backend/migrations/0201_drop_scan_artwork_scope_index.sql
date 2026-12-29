-- 同一批待执行的迁移在一个事务里：先执行前面留下的延迟外键检查，否则删索引会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

-- 同一封面范围只留第一份内嵌封面，由扫描进程在内存里判断，没有查询再用这条索引；留着只会让每条带封面的暂存行多算一次 md5、多写一条索引。
DROP INDEX scan_observations_artwork_scope_idx;
