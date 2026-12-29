<?php
declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\Context\ApplicationContext;
use Hyperf\Contract\ConfigInterface;
use Hyperf\Contract\StdoutLoggerInterface;
use Hyperf\Coordinator\Constants;
use Hyperf\Coordinator\CoordinatorManager;
use Hyperf\Crontab\Crontab;
use Hyperf\Crontab\Mutex\RedisTaskMutex;
use Hyperf\Crontab\Parser;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Redis\RedisFactory;
use Psr\Log\NullLogger;

$h=getenv('HYPERF_PHP_HOME');
$l=require $h.'/root/vendor/autoload.php';
foreach(['Crontab','Redis'] as $pkg) $l->addPsr4('Hyperf\\'.$pkg.'\\',$h.'/hyperf/src/'.strtolower($pkg).'/src/');
function output(mixed $v):void{
    fwrite(STDOUT,json_encode($v,JSON_THROW_ON_ERROR|JSON_UNESCAPED_SLASHES)."\n");
    fflush(STDOUT);
}
if ($argv[1]==='parse') {
    $p=new Parser();
    $obs=[];
    foreach (json_decode(file_get_contents(__DIR__.'/cases.json'),true,512,JSON_THROW_ON_ERROR) as $row) {
        [$id,$spec,$utc,$tz]=$row;
        try {
            $dates=$p->parse($spec,strtotime($utc),$tz);
            $obs[$id]=array_map(fn($d)=>$d->format('Y-m-d\TH:i:sP'),$dates);
        } catch (InvalidArgumentException) { $obs[$id]=null; }
    }
    output($obs);
    exit;
}

final class ObserveMutex extends RedisTaskMutex {
    public function key(Crontab $c): string {return $this->getMutexName($c);}
}
$config=new Config(['redis'=>['default'=>['host'=>'127.0.0.1','port'=>16379,'db'=>0,'timeout'=>2.0,'read_timeout'=>2.0,
    'pool'=>['min_connections'=>1,'max_connections'=>2,'wait_timeout'=>2.0]]]]);
$container=ApplicationContext::setContainer(new Container(new DefinitionSource([])));
$container->set(ConfigInterface::class,$config);
$container->set(StdoutLoggerInterface::class,new class extends NullLogger implements StdoutLoggerInterface {});
$name=$argv[2];
if (!str_starts_with($name,'m4lab-')) throw new LogicException('invalid lab name');
Swoole\Coroutine\run(function ()use($name,$config) {
    $m=new ObserveMutex(new RedisFactory($config));
    $task=(new Crontab())->setName($name)->setRule('* * * * *')->setMutexExpires(2);
    $owned=$m->create($task);
    output(['key'=>$m->key($task),'acquired'=>$owned]);
    if ($owned && trim((string)fgets(STDIN))==='release') {
        $m->remove($task);
        output(['exists'=>$m->exists($task)]);
    }
    CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
});
