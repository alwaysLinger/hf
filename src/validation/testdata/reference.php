<?php
declare(strict_types=1);

use Hyperf\Resource\Json\JsonResource;
use Hyperf\Translation\ArrayLoader;
use Hyperf\Translation\Translator;
use Hyperf\Validation\Validator;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
foreach (['Validation', 'Resource', 'Translation'] as $ns) {
    $loader->addPsr4("Hyperf\\$ns\\", "$home/hyperf/src/" . strtolower($ns) . '/src/');
}

class Receipt extends JsonResource
{
    public function toArray(): array
    {
        return [
            'id' => $this->resource['id'],
            'amount' => $this->when($this->resource['visible'], fn () => $this->resource['amount']),
        ];
    }
}

$tr = new Translator(new ArrayLoader(), 'en');
$rows = [['id'=>'31', 'visible'=>false, 'amount'=>14], ['id'=>'32', 'visible'=>true, 'amount'=>0]];
$input = ['lines'=>[['id'=>0], ['id'=>'  '], []], 'paid'=>false];
$validator = new Validator($tr, $input, ['lines.*.id'=>'required', 'paid'=>'required']);
$validator->fails();
$failures = array_keys($validator->failed());
$numeric = new Validator($tr, ['id'=>'7'], ['id'=>'integer']);
echo json_encode([
    'failed'=>$failures, 'quoted_integer'=>$numeric->passes(),
    'rows'=>Receipt::collection($rows)->resolve(), 'empty'=>Receipt::collection([])->resolve(),
], JSON_THROW_ON_ERROR), PHP_EOL;
