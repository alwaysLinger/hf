<?php

declare(strict_types=1);

use Carbon\CarbonImmutable;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

$times = [];
foreach (['2025-01-01T00:15:20.123456789+05:30', '2024-02-29T23:45:00.000001-03:00'] as $input) {
    $utc = CarbonImmutable::parse($input)->utc();
    $times[] = [
        'input' => $input,
        'seconds' => $utc->toDateTimeString(),
        'micros' => $utc->toDateTimeString('microsecond'),
    ];
}
echo json_encode($times, JSON_THROW_ON_ERROR);
