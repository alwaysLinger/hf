<?php

declare(strict_types=1);

use Hyperf\Translation\ArrayLoader;
use Hyperf\Translation\Translator;
use Hyperf\Validation\Validator;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
foreach (['Validation', 'Translation'] as $ns) {
    $loader->addPsr4("Hyperf\\$ns\\", "$home/hyperf/src/" . strtolower($ns) . '/src/', true);
}
if ((new ReflectionClass(Validator::class))->getFileName() !== realpath("$home/hyperf/src/validation/src/Validator.php")) {
    throw new RuntimeException('Unexpected Validator source');
}

$tr = new Translator(new ArrayLoader(), 'en');
$rows = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);
$results = [];
foreach ($rows as $row) {
    if (isset($row['form'])) {
        parse_str($row['form'], $row['input']);
    }
    $validator = new Validator($tr, $row['input'], [$row['path'] => $row['rule']]);
    $validator->fails();
    $failed = [];
    foreach ($validator->failed() as $path => $rules) {
        foreach (array_keys($rules) as $name) {
            $failed[] = $path . ':' . strtolower(preg_replace('/(?<!^)[A-Z]/', '_$0', $name));
        }
    }
    $results[] = implode(',', $failed);
}
echo json_encode($results, JSON_THROW_ON_ERROR), PHP_EOL;
