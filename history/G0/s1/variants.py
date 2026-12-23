"""Single-edit controls in throwaway copies. The accepted starting SHA is checked by the runner."""
import hashlib
TARGET="model/channel_priority.go"
SOURCE="ead30aa454b9b746cd0b7110f2b2ba0a9bcabce164325c61e8e5d00a59f1cdfa"
SUITE="03dd944c28ec732425c041a2cbd7d7c9e4c6386e69ce50e2d2d046956fac658b"
ARCHIVE="313db893ea5a43d42d155f765c466ac3b66a5d2e503fe550b1fbb67cae64304b"
URL="https://codeload.github.com/QuantumNous/new-api/tar.gz/refs/tags/v1.0.0-rc.53"
BASE="^TestChannelPriority(Plan|DatabaseMatrix)$"
ORACLE="^TestG0S1$"
C="if err := tx.Model(&Channel{}).Where"
A="if err := tx.Model(&Ability{}).Where"
T="if err == nil && !move.Preview {"
CASES=[
# id, expectation, family, purpose, old token, new token
("S1-00","ok","control","原版", "", ""),
("S1-01","ok","control","传递事务局部别名",C,"dst := tx\n\t\t\tif err := dst.Model(&Channel{}).Where"),
("S1-02","ok","control","从事务派生独立会话",C,"if err := tx.Session(&gorm.Session{}).Model(&Channel{}).Where"),
("S1-03","fault","pool","第一张表误用连接池",C,C.replace("tx.","DB.")),
("S1-04","fault","pool","第二张表误用连接池",A,A.replace("tx.","DB.")),
("S1-05","fault","pool","通过局部别名误用连接池",C,"dst := DB\n\t\t\tif err := dst.Model(&Channel{}).Where"),
("S1-06","fault","pool","调用同文件返回连接池的函数",C,"if err := g0Store().Model(&Channel{}).Where"),
("S1-07","fault","publish","预览也触发同步意图",T,"if err == nil {"),
("S1-08","fault","publish","回滚也触发同步意图",T,"if !move.Preview {"),
("S1-09","fault","publish","成功后重复同步","BumpSyncTopic(SyncTopicChannels)","BumpSyncTopic(SyncTopicChannels)\n\t\tBumpSyncTopic(SyncTopicChannels)"),
("S1-10","fault","mirror","误把全量同步限制到 default 组",A,A.replace(").Where",').Where(map[string]any{"group":"default"}).Where')),
]
def variant(data,case):
 assert hashlib.sha256(data).hexdigest()==SOURCE
 key,_,_,_,old,new=case
 if key=='S1-00':return data
 assert data.count(old.encode())==1
 out=data.replace(old.encode(),new.encode())
 if key=='S1-06':out+=b'\nfunc g0Store() *gorm.DB { return DB }\n'
 return out
