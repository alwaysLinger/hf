<?php
declare(strict_types=1);

use Hyperf\Carbon\Carbon;
use Hyperf\Config\Config;
use Hyperf\Constants\ConstantsCollector;
use Hyperf\Constants\ConstantsTrait;
use Hyperf\Di\Container;
use Hyperf\Di\Definition\DefinitionSource;
use Hyperf\Rpn\Calculator;
use Hyperf\Support\Filesystem\Filesystem;
use Hyperf\Translation\ArrayLoader;
use Hyperf\Translation\Translator;
use Hyperf\View\Engine\EngineInterface;
use Hyperf\View\Mode;
use Hyperf\View\Render;
use Hyperf\ViewEngine\Compiler\BladeCompiler;
use Hyperf\ViewEngine\Engine\CompilerEngine;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
foreach (['Carbon'=>'carbon', 'Constants'=>'constants', 'Rpn'=>'rpn', 'Translation'=>'translation',
          'View'=>'view', 'ViewEngine'=>'view-engine'] as $ns=>$dir) {
    $loader->addPsr4("Hyperf\\$ns\\", "$home/hyperf/src/$dir/src/");
}

class Status {
    use ConstantsTrait;
    const PAID = 20;
}
ConstantsCollector::set(Status::class, [Status::PAID => ['message'=>'order.paid']]);
$dict = (new ArrayLoader())->addMessages('en', 'order', [
    'paid'=>':Name paid :amount',
    'items'=>'{0} empty|{1} one|[2,*] :count items',
    'state'=>'paid',
]);
$dict->addMessages('zh', 'order', ['state'=>'已付款']);
$tr = new Translator($dict, 'en');
$tr->setFallback('en');
$calc = new Calculator();
$time = Carbon::parse('2025-02-01T01:02:03.123456+08:00');
$initial = $time->toJSON();
$alias = $time;
$tomorrow = $time->addDay();

// Run only this fixed, trusted Blade template in a private directory.
$cache = sys_get_temp_dir() . '/hf-view-' . bin2hex(random_bytes(12));
if (!mkdir($cache, 0700)) {
    throw new RuntimeException('temporary views unavailable');
}
try {
    file_put_contents("$cache/order.blade.php", '<p>@if($paid){{ $name }}@else unpaid @endif</p>');
    $engine = new class(new CompilerEngine(new BladeCompiler(new Filesystem(), $cache))) implements EngineInterface {
        public function __construct(private CompilerEngine $compiler) {}
        public function render(string $template, array $data, array $config): string {
            return $this->compiler->get($template, $data);
        }
    };
    $container = new Container(new DefinitionSource([]));
    $container->set(EngineInterface::class, $engine);
    $view = new Render($container, new Config(['view'=>['engine'=>EngineInterface::class, 'mode'=>Mode::SYNC]]));
    $result = $view->getContents("$cache/order.blade.php", ['paid'=>true, 'name'=>'<Ada & Ben>']);
    file_put_contents("$cache/link.blade.php", '<a href="{{ $url }}">link</a>');
    $link = $view->getContents("$cache/link.blade.php", ['url'=>'legacy:order-1']);
} finally {
    foreach (glob("$cache/*") as $file) {
        unlink($file);
    }
    rmdir($cache);
}
echo json_encode([
    'initial'=>$initial,
    'tomorrow'=>$tomorrow->toJSON(),
    'message'=>Status::getMessage(Status::PAID),
    'unknown'=>Status::getMessage(999),
    'translation'=>$tr->get('order.paid', ['name'=>'ada', 'amount'=>'10'], 'fr'),
    'items'=>$tr->choice('order.items', 3, [], 'en'),
    'total'=>$calc->calculate('[0] 3 / 3 *', ['-1'], 2),
    'view'=>$result,
    'alias'=>$alias->toJSON(),
    'region'=>$tr->get('order.state', [], 'zh_TW'),
    'binding'=>$calc->calculate('[0]', ['-1'], 2),
    'link'=>$link,
], JSON_THROW_ON_ERROR), PHP_EOL;
