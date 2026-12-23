<?php
declare(strict_types=1);
use Hyperf\Dag\{Dag,Vertex};
use Hyperf\Task\{Task,TaskExecutor,ChannelFactory};
use Hyperf\Task\Listener\{OnTaskListener,OnFinishListener};
use Hyperf\Serializer\ExceptionNormalizer;
use Hyperf\Framework\Event\{OnTask,OnFinish};
use Swoole\Coroutine as Co;
use Swoole\Server;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
$loader->addPsr4('Symfony\\Component\\Serializer\\',getenv('JOB_LAB').'/serializer-7.4.0');
foreach (['Task','Dag'] as $name) {
    $loader->addPsr4("Hyperf\\$name\\", "$home/hyperf/src/".strtolower($name)."/src/");
}
if ($argv[1] !== 'task') {
    Co\run(function () use ($argv) {
        $live = $peak = 0;
        $branch = function ($add) use (&$live,&$peak) {
            return function ($r) use ($add,&$live,&$peak) {
                $peak = max($peak, ++$live);
                Co::sleep(0.04);
                --$live;
                return $r['A']+$add;
            };
        };
        $dag = (new Dag)->setConcurrency(2);
        $bad = $argv[1] === 'fail';
        foreach (['A'=>fn()=>1,'B'=>$bad ? fn()=>throw new RuntimeException('dag-fault') : $branch(1),
                  'C'=>$branch(2),'D'=>fn($r)=>$r['B']+$r['C']] as $k=>$fn) {
            $dag->addVertex($v[$k]=Vertex::make($fn,$k));
        }
        foreach (['AB','AC','BD','CD'] as $e) $dag->addEdge($v[$e[0]],$v[$e[1]]);
        $out = ['diamond'=>$dag->run(),'peak'=>$peak];
        foreach (['cycle'=>['AB','BA'],'self'=>['AA']] as $k=>$edges) {
            $g = new Dag;
            foreach (['A','B'] as $i) $g->addVertex($v[$i]=Vertex::make(fn()=>0,$i));
            foreach ($edges as $e) $g->addEdge($v[$e[0]],$v[$e[1]]);
            $out[$k] = $g->checkCircularDependencies();
        }
        echo json_encode($out,JSON_THROW_ON_ERROR),"\n";
    });
    exit;
}
class Fixture {
    public function job(string $mode, string $path): array {
        if ($mode === 'error') throw new RuntimeException('task-fault',731);
        if ($mode === 'late') {
            Co::sleep(0.15);
            file_put_contents($path,'committed');
        }
        return [$mode,getmypid()];
    }
}
$container = new class implements Psr\Container\ContainerInterface {
    private array $services = [];
    public function has(string $id): bool {return in_array($id,[Fixture::class,ChannelFactory::class,ExceptionNormalizer::class],true);}
    public function get(string $id): mixed {return $this->services[$id] ??= new $id;}
};
$server = new Server('127.0.0.1',0,SWOOLE_PROCESS);
$server->set(['worker_num'=>1,'task_worker_num'=>1,'task_enable_coroutine'=>true,'enable_coroutine'=>true,
              'log_level'=>SWOOLE_LOG_ERROR]);
$server->on('Receive', static function(){});
$server->on('Task', function($s,$task) use ($container) {
    $event = new OnTask($s,$task);
    (new OnTaskListener($container))->process($event);
    $task->finish($event->result);
});
$server->on('Finish',function($s,$id,$data) use ($container) {
    (new OnFinishListener($container))->process(new OnFinish($s,$id,$data));
});
$server->on('WorkerStart',function($s,$id) use ($container,$argv) {
    if ($id !== 0) return;
    $path = $argv[2];
    try {
        $ex = new TaskExecutor($container->get(ChannelFactory::class),$container->get(ExceptionNormalizer::class));
        $ex->setServer($s);
        $run = fn($m,$t=1.0)=>$ex->execute(new Task([Fixture::class,'job'],[$m,$path]),$t);
        $out = ['caller'=>getmypid(),'ok'=>$run('ok'),'swoole'=>swoole_version(),'php'=>PHP_VERSION];
        try {$run('error');} catch (Throwable $e) {$out['error']=[$e::class,$e->getMessage(),$e->getCode()];}
        try {$run('late',0.025);} catch (Throwable $e) {$out['timeout']=$e::class;}
        $out['effect_at_timeout']=file_exists($path);
        for ($i=0; $i<100 && !file_exists($path); ++$i) Co::sleep(.01);
        $out['effect_later']=file_get_contents($path);
        $out['next']=$run('next');
        echo json_encode($out,JSON_THROW_ON_ERROR),"\n";
    } catch(Throwable $e) {fwrite(STDERR,(string)$e);} finally {$s->shutdown();}
});
$server->start();
