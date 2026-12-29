<?php

declare(strict_types=1);

use Hyperf\Collection\Collection;

$home = getenv('HYPERF_PHP_HOME');
$loader = require "$home/root/vendor/autoload.php";
$loader->addPsr4('Hyperf\\Collection\\', "$home/hyperf/src/collection/src/", true);
if ((new ReflectionClass(Collection::class))->getFileName() !== realpath("$home/hyperf/src/collection/src/Collection.php")) {
    throw new RuntimeException('Unexpected Collection source');
}

$cases = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);
$results = [];
foreach ($cases as $case) {
    $items = new Collection($case['Items']);
    $key = static fn (array $item) => $item['Kind'];
    $groups = [];
    foreach ($items->groupBy($key) as $kind => $group) {
        $groups[] = ['Key' => (string) $kind, 'Items' => $group->all()];
    }
    $results[] = [
        'Mapped' => $items->map(static fn (array $item) => $item['N'] * 2)->all(),
        'Filtered' => $items->filter(static fn (array $item) => $item['N'] > 0)->values()->all(),
        'Grouped' => $groups,
        'Keyed' => (object) $items->keyBy($key)->all(),
        'Chunks' => $items->chunk($case['Size'])->map(static fn (Collection $chunk) => $chunk->values()->all())->all(),
    ];
}
echo json_encode($results, JSON_THROW_ON_ERROR), PHP_EOL;
