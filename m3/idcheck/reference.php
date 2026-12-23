<?php
declare(strict_types=1);

use Hyperf\Config\Config;
use Hyperf\Snowflake\Configuration;
use Hyperf\Snowflake\Meta;
use Hyperf\Snowflake\MetaGeneratorInterface;
use Hyperf\Snowflake\MetaGenerator\RedisMilliSecondMetaGenerator;
use Hyperf\Snowflake\IdGenerator\SnowflakeIdGenerator;
use Hyperf\Snowflake\Exception\SnowflakeException;

$home = getenv('HYPERF_PHP_HOME');
$dir = "$home/hyperf/src/snowflake/src";
$loader = require "$home/root/vendor/autoload.php";
$loader->addPsr4('Hyperf\\Snowflake\\', $dir, true);
if (PHP_INT_SIZE !== 8 || realpath((new ReflectionClass(SnowflakeIdGenerator::class))->getFileName()) !== realpath("$dir/IdGenerator/SnowflakeIdGenerator.php")) {
    throw new RuntimeException('Require 64-bit PHP and pinned Hyperf sources');
}

// Use the upstream clock-transition and ID algorithms. Supply only the clock
// and node numbers. The parent poll cannot spin once the input is exhausted.
final class Clock extends RedisMilliSecondMetaGenerator {
    public function __construct(public int $ms, int $epoch = MetaGeneratorInterface::DEFAULT_BEGIN_SECOND) {
        parent::__construct(new Configuration(), $epoch, new Config([]));
    }
    public array $ticks = [];
    public int $remaining = 5000;
    public function getTimestamp(): int {
        if (--$this->remaining < 0) throw new RuntimeException('clock script exhausted');
        if ($this->ticks) $this->ms = array_shift($this->ticks);
        return $this->ms;
    }
    public function getDataCenterId(): int { return 7; }
    public function getWorkerId(): int { return 19; }
}

function exportMeta(Meta $m): array {
    return ['epoch'=>$m->getBeginTimestamp(),'ms'=>$m->getTimestamp(),'dc'=>$m->getDataCenterId(),'worker'=>$m->getWorkerId(),'seq'=>$m->getSequence()];
}
function readJson(string $path): array {
    return json_decode(file_get_contents($path),true,512,JSON_THROW_ON_ERROR);
}
function checked(string $name, array $actual, array $expected): void {
    if ($actual != $expected) throw new RuntimeException("mismatch in $name");
}

$peer = isset($argv[1]) ? readJson($argv[1]) : null;
$epoch = MetaGeneratorInterface::DEFAULT_BEGIN_SECOND * 1000;
$config = new Configuration();
$result = ['layout'=>[$config->getTimestampBits(),$config->getDataCenterIdBits(),$config->getWorkerIdBits(),$config->getSequenceBits()],'default_epoch'=>$epoch];
foreach (readJson(__DIR__ . '/cases.json') as $v) {
    $name = $v['name'];
    unset($v['name']);
    $gen = new SnowflakeIdGenerator(new Clock($v['ms'],intdiv($v['epoch'],1000)));
    $id = $gen->generate(new Meta($v['dc'],$v['worker'],$v['seq'],$v['ms'],$v['epoch']));
    $wire = $peer===null ? (string)$id : $peer['vectors'][$name]['id'];
    if (!is_string($wire) || (string)$id !== $wire) throw new RuntimeException("ID mismatch $name");
    $meta = exportMeta($gen->degenerate((int)$wire));
    checked($name,$meta,$v);
    $result['vectors'][$name] = ['id'=>(string)$id,'decoded'=>$meta];
}

$clock = new Clock($epoch+100);
$gen = new SnowflakeIdGenerator($clock);
function emit(SnowflakeIdGenerator $gen):array {
    $id = $gen->generate();
    $m = $gen->degenerate($id);
    return [$m->getTimestamp(),$m->getSequence(),(string)$id];
}
$result['transitions']['initial_same'] = emit($gen);
$clock->ms++;
$result['transitions']['new_ms'] = emit($gen);
for ($i=1;$i<=4094;$i++){
    $row=emit($gen);
    if($row[1]!==$i) throw new RuntimeException('unexpected sequence');
}
$result['transitions']['last_auto'] = $row;
$clock->ticks=[$epoch+101,$epoch+101,$epoch+102];
$result['transitions']['rollover'] = emit($gen);
$clock->ms=$epoch+100;
try { emit($gen);throw new RuntimeException('backwards accepted'); }
catch(SnowflakeException $e){if(!str_contains($e->getMessage(),'Clock moved backwards')) throw $e; $result['transitions']['rollback']='rejected';}
$clock->ms=$epoch+103;
$result['transitions']['recovered']=emit($gen);
try { emit(new SnowflakeIdGenerator(new Clock($epoch-1)));throw new RuntimeException('before epoch accepted'); }
catch(SnowflakeException $e){if(!str_contains($e->getMessage(),'beginTimestamp'))throw $e; $result['transitions']['pre_epoch']='rejected';}
echo json_encode($result,JSON_THROW_ON_ERROR|JSON_PRETTY_PRINT)."\n";
