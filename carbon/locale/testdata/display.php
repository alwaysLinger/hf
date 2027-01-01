<?php

declare(strict_types=1);

use Carbon\CarbonImmutable;
use Composer\InstalledVersions;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

if (InstalledVersions::getPrettyVersion('nesbot/carbon') !== '3.16.1') {
    throw new RuntimeException('Expected nesbot/carbon 3.16.1 from php/runtime/composer.lock');
}

$now = CarbonImmutable::parse('2025-02-01T09:04:05+08:00');
$result = ['now' => $now->format('c')];
foreach (['zh', 'en'] as $locale) {
    $date = $now->locale($locale);
    foreach (['YYYY年M月D日 dddd', 'dddd, MMMM D, YYYY', 'HH:mm:ss', 'L', 'LL'] as $pattern) {
        $result[$locale]['iso'][$pattern] = $date->isoFormat($pattern);
    }
    $diff = static fn (int $seconds) => $date->addSeconds($seconds)
        ->diffForHumans($now, CarbonImmutable::DIFF_RELATIVE_TO_NOW);
    $result[$locale]['diff'][0] = $diff(0);
    foreach ([1, 60, 3600, 86400, 604800] as $unit) {
        foreach ([-2, -1, 1, 2] as $n) {
            $result[$locale]['diff'][$n * $unit] = $diff($n * $unit);
        }
    }
}
echo json_encode($result, JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE);
