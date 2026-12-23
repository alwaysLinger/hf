<?php
declare(strict_types=1);

use Hyperf\Cache\Driver\RedisDriver;
use Hyperf\Codec\Packer\JsonPacker;
use Hyperf\Database\Model\Register;
use Hyperf\Database\Model\Model;
use Hyperf\ModelCache\Cacheable;
use Hyperf\ModelCache\CacheableInterface;
use Hyperf\ModelCache\ConfigProvider as ModelProvider;

// Exercise the pinned model-cache listeners and invalidation queue. Only the
// storage method is specialized so the Redis key and DEL count are observable.
final class Tracked extends Model implements CacheableInterface
{
    use Cacheable;
    protected ?string $table='m3_orders';
    protected string $keyType='string';
    public bool $timestamps=false;
    public bool $incrementing=false;
    public static array $deleted=[];
    public static RedisDriver $store;
    public function deleteCache(): bool {
        self::$deleted[]=(string)$this->id;
        return self::$store->delete('m3:tracked:'.$this->id);
    }
}
function addTrackers($listeners): void {
    foreach ((new ModelProvider())()['listeners'] as $class) {
        $listener=new $class();
        foreach ($listener->listen() as $type) {
            $listeners->on($type,[$listener,'process']);
        }
    }
}
function modelProbe($container,$obs): array {
    $db=Register::resolveConnection();
    $cache=Tracked::$store=new RedisDriver($container,['prefix'=>'','packer'=>JsonPacker::class]);
    $log=[];
    $record=function(string $step,string $id) use($db,$cache,&$log){
        $log[$step]=['cached'=>$cache->fetch('m3:tracked:'.$id)[0],
            'version'=>(int)$db->table('m3_orders')->where('id',$id)->first()->version,
            'deletes'=>Tracked::$deleted];
    };
    $change=static function(string $id) {
        $m=Tracked::query()->where('id',$id)->firstOrFail();
        $m->version=2;
        $m->save();
    };
    foreach(['800','801','802','803'] as $id) $cache->set('m3:tracked:'.$id,1,120);
    $db->beginTransaction();
    $change('800');
    $record('in_tx','800');
    $db->rollBack();
    $record('rollback','800');
    $db->transaction(static fn() => $change('801'));
    $record('next_commit_old','800');
    $record('next_commit_new','801');
    $db->beginTransaction();
    $db->beginTransaction();
    $change('802');
    $db->rollBack();
    $db->commit();
    $record('savepoint_rollback','802');
    $db->table('m3_orders')->where('id','803')->update(['version'=>2]);
    $record('bulk','803');
    foreach(['800','801','802','803'] as $id) $cache->delete('m3:tracked:'.$id);
    return ['observations'=>$log,'events'=>$obs->events];
}
