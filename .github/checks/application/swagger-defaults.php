<?php

declare(strict_types=1);

// Compare two allowed dependency versions without loading either into the PHP process.
require __DIR__ . '/scan-annotations.php';

if (!in_array($argc, [3, 4], true) || ($argc === 4 && $argv[3] !== '--write')) {
    fwrite(STDERR, "usage: php swagger-defaults.php SWAGGER4_ROOT SWAGGER6_ROOT [--write]\n");
    exit(2);
}

$declarations = dirname(__DIR__, 3) . '/internal/acceptance/testdata/annotations/declarations.csv';
$input = fopen($declarations, 'r');
$fields = fgetcsv($input, escape: '');
$parents = [];
while (($row = fgetcsv($input, escape: '')) !== false) {
    $item = array_combine($fields, $row);
    if ($item['package'] === 'swagger' && str_starts_with($item['constructor'], 'external ')) {
        $parents[$item['name']] = $item['parent'];
    }
}
if (count($parents) !== 37) {
    throw new RuntimeException('Review external Swagger constructors');
}

$signatures = [];
foreach (['4.11.1' => $argv[1], '6.20.5' => $argv[2]] as $version => $root) {
    $types = $unused = [];
    foreach (glob("$root/src/Attributes/*.php") as $path) {
        collect($types, $unused, 'src/Attributes/' . basename($path), file_get_contents($path), '');
    }
    if (!$types) {
        throw new RuntimeException("No attributes at $root");
    }
    foreach ($parents as $name => $parent) {
        $signatures[$name][$version] = isset($types[$parent])
            ? constructor($types, $parent)
            : ['missing', 'unknown'];
    }
}

$out = fopen('php://memory', 'w+');
fputcsv($out, ['version', 'name', 'parent', 'constructor', 'parameters', 'change'], escape: '');
$changed = 0;
foreach ($signatures as $name => $versions) {
    // Line number drift alone is not a signature change.
    $different = count(array_unique(array_column($versions, 1))) > 1;
    $changed += (int) $different;
    foreach ($versions as $version => [$location, $params]) {
        $status = $params === 'unknown' ? 'unresolved' : ($different ? 'changed' : 'same');
        fputcsv($out, [$version, $name, $parents[$name], $location, $params, $status], escape: '');
    }
}
rewind($out);
saveTable('swagger-defaults', stream_get_contents($out), $argc === 4);
printf("Swagger: %d external constructors compared, %d differing signatures\n", count($parents), $changed);
