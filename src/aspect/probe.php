<?php

declare(strict_types=1);

// The worker must run in a fresh PHP process for each mode. Hyperf's class
// loader cannot replace a class once that class has already been loaded.
function runMode(string $vendor, string $project, bool $woven): array
{
    foreach (['app', 'config/autoload', 'runtime'] as $path) {
        mkdir("$project/$path", 0700, true);
    }
    foreach (['composer.json', 'composer.lock'] as $name) {
        copy(dirname($vendor) . "/$name", "$project/$name");
    }
    symlink($vendor, "$project/vendor");
    copy(__DIR__ . '/fixture/annotations.php', "$project/config/autoload/annotations.php");
    copy(__DIR__ . '/fixture/Target.php', "$project/app/Target.php");
    copy(__DIR__ . '/fixture/probe.php', "$project/probe.php");
    if ($woven) {
        copy(__DIR__ . '/fixture/StepAspect.php', "$project/app/StepAspect.php");
    }
    $command = [PHP_BINARY, '-d', 'swoole.use_shortname=Off', 'probe.php', "$project/generated.php"];
    $worker = proc_open($command, [1 => ['pipe', 'w'], 2 => STDERR], $pipes, $project);
    if (!is_resource($worker)) {
        throw new RuntimeException('Cannot launch isolated PHP worker');
    }
    $json = stream_get_contents($pipes[1]);
    fclose($pipes[1]);
    if (proc_close($worker) !== 0) {
        throw new RuntimeException("PHP worker failed: $json");
    }
    $out = json_decode($json, true, flags: JSON_THROW_ON_ERROR);
    $expected = $woven ? 'runtime/container/proxy/LocalAspectProbe_Target.proxy.php' : 'app/Target.php';
    if (ltrim($out['di'], 'v') !== '3.2.9'
        || $out['loaded_from'] !== $expected
        || $out['source_sha256'] !== hash_file('sha256', __DIR__ . '/fixture/Target.php')
        || $out['loaded_sha256'] !== hash_file('sha256', "$project/$expected")
        || count($out['cases']) !== 8) {
        throw new RuntimeException('Unexpected Hyperf version, loaded class or case count');
    }
    if ($woven) {
        $code = file_get_contents("$project/generated.php");
        if (hash('sha256', $code) !== $out['loaded_sha256']
            || substr_count($code, 'self::__proxyCall(') !== 1
            || !str_contains($code, 'return $this->step($error);')) {
            throw new RuntimeException('Unexpected proxy implementation');
        }
    }
    return $out['cases'];
}

function cleanProject(string $project): void
{
    foreach (new FilesystemIterator($project) as $entry) {
        if (!$entry->isLink() && $entry->isDir()) {
            cleanProject($entry->getPathname());
        } else {
            unlink($entry->getPathname());
        }
    }
    rmdir($project);
}

$autoload = realpath($argv[1] ?? '');
if (!$autoload || !is_file($autoload) || basename($autoload) !== 'autoload.php') {
    throw new InvalidArgumentException('Supply the path to vendor/autoload.php');
}
$tmp = sys_get_temp_dir() . '/m1-aspect-' . bin2hex(random_bytes(12));
if (!mkdir($tmp, 0700)) {
    throw new RuntimeException('Cannot create temporary directory');
}
$rows = [];
try {
    foreach (['plain', 'woven'] as $mode) {
        $cases = runMode(dirname($autoload), "$tmp/$mode", $mode === 'woven');
        foreach ($cases as $name => $value) {
            $rows[] = ['case' => $mode . '_' . str_replace('.', '_', $name), 'value' => $value];
        }
    }
} finally {
    cleanProject($tmp);
}
echo json_encode($rows, JSON_THROW_ON_ERROR), PHP_EOL;
