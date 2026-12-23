<?php
declare(strict_types=1);
use Hyperf\Contract\ProcessInterface;
use Hyperf\Process\ProcessManager as P;
use Hyperf\Memory\AtomicManager as A;
use Hyperf\Memory\TableManager as T;
use Hyperf\Memory\LockManager as L;

define('BASE_PATH',__DIR__);
$base=getenv('HYPERF_PHP_HOME');
$loader=require "$base/root/vendor/autoload.php";
foreach (['process','memory','contract'] as $pkg) {
    $loader->addPsr4("Hyperf\\" . ucfirst($pkg) . "\\", "$base/hyperf/src/$pkg/src/",true);
}
function rejected(callable $f): bool {
    try { $f(); } catch (RuntimeException) { return true; }
    return false;
}
$job=new class implements ProcessInterface {
    public function bind($server): void {}
    public function isEnable($server): bool { return true; }
    public function handle(): void {
        $a=A::get('k'); $l=L::get('k'); $t=T::get('k');
        for ($i=0;$i<500;$i++) {
            $a->add(1);
            if (!$l->lock()) throw new RuntimeException('lock');
            try {
                if (!$t->set('total',['n'=>$t->get('total','n')+1])) throw new RuntimeException('set');
            } finally { $l->unlock(); }
        }
    }
};
P::register($job); P::register($job);
$guard=['count'=>count(P::all())];
P::setRunning(true);
$guard['late']=rejected(fn()=>P::register($job));
P::clear();
$guard['after_clear']=[count(P::all()),P::isRunning(),rejected(fn()=>P::register($job))];
P::setRunning(false); P::register($job);
$guard['reopened']=count(P::all());
P::setRunning(true);
A::initialize('k');
L::initialize('k',SWOOLE_MUTEX);
$t=T::initialize('k',128);
$t->column('n', Swoole\Table::TYPE_INT,8);
$t->create(); $t->set('total',['n'=>0]);
$workers=[];
for ($i=0;$i<4;$i++) {
    $p=new Swoole\Process(static function() {
        P::all()[0]->handle();
        P::clear();
    },false,0,false);
    $pid=$p->start();
    if (!$pid) throw new RuntimeException('fork');
    $workers[$pid]=$p;
}
$done=[];
while ($workers) {
    $exit=Swoole\Process::wait(true);
    if (!$exit || !isset($workers[$exit['pid']]) || $exit['code'] || $exit['signal']) throw new RuntimeException('child');
    $done[]=$exit; unset($workers[$exit['pid']]);
}
$a=A::get('k'); $l=L::get('k');
$result=['runtime'=>[PHP_VERSION,swoole_version()],'registration'=>$guard,'reaped'=>$done,
         'parent_jobs'=>count(P::all()),'totals'=>[$a->get(), $t->get('total','n')]];
A::clear('k'); T::clear('k'); L::clear('k');
$result['missing']=[rejected(fn()=>A::get('k')),rejected(fn()=>T::get('k')),rejected(fn()=>L::get('k'))];
$result['retained']=[$a->get(),$t->get('total','n'),$l->lock()];
$l->unlock(); $t->destroy();
P::setRunning(false); P::clear();
echo json_encode($result,JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR),"\n";
