<?php

declare(strict_types=1);

// The proxy must be created before PHP loads the target in the worker.
function cleanProject(string $dir): void
{
    foreach (new FilesystemIterator($dir) as $entry) {
        if (!$entry->isLink() && $entry->isDir()) {
            cleanProject($entry->getPathname());
        } else {
            unlink($entry->getPathname());
        }
    }
    rmdir($dir);
}

$autoload = realpath($argv[1] ?? '');
if (!$autoload || !is_file($autoload) || basename($autoload) !== 'autoload.php') {
    throw new InvalidArgumentException('Supply the path to vendor/autoload.php');
}
$project = sys_get_temp_dir() . '/m2-weaving-' . bin2hex(random_bytes(12));
if (!mkdir($project, 0700)) {
    throw new RuntimeException('Cannot create project');
}
try {
    foreach (['app', 'caller', 'config/autoload', 'runtime'] as $path) {
        mkdir("$project/$path", 0700, true);
    }
    symlink(dirname($autoload), "$project/vendor");
    foreach (['composer.json', 'composer.lock'] as $name) {
        copy(dirname($autoload, 2) . "/$name", "$project/$name");
    }
    foreach (['app/*.php', 'caller/*.php', 'worker.php'] as $pattern) {
        foreach (glob(__DIR__ . "/fixture/$pattern") as $file) {
            $dest = $project . substr($file, strlen(__DIR__ . '/fixture'));
            if (!copy($file, $dest) || hash_file('sha256', $file) !== hash_file('sha256', $dest)) {
                throw new RuntimeException("Failed to copy $file");
            }
        }
    }
    copy(__DIR__ . '/fixture/annotations.php', "$project/config/autoload/annotations.php");
    $worker = proc_open([PHP_BINARY, '-d', 'swoole.use_shortname=Off', 'worker.php'],
        [1 => ['pipe', 'w'], 2 => STDERR], $pipes, $project);
    if (!is_resource($worker)) {
        throw new RuntimeException('Cannot start PHP worker');
    }
    $raw = stream_get_contents($pipes[1]);
    fclose($pipes[1]);
    if (proc_close($worker) !== 0) {
        throw new RuntimeException("PHP worker failed: $raw");
    }
    $rows = json_decode($raw, true, flags: JSON_THROW_ON_ERROR);
    if (count($rows) !== 16) {
        throw new RuntimeException('Incomplete probe');
    }
    echo $raw;
} finally {
    cleanProject($project);
}
