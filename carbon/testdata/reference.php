<?php

declare(strict_types=1);

use Carbon\CarbonImmutable;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

$at = static fn (string $date) => CarbonImmutable::parse("$date 12:34:56.123456", 'America/New_York');
$jan = $at('2025-01-31');
$leap = $at('2024-02-29');
$dates = [
    'overflow' => $jan->addMonths(1),
    'clamp' => $jan->addMonthsNoOverflow(1),
    'anchored' => $jan->addMonthsNoOverflow(2),
    'chained' => $jan->addMonthsNoOverflow(1)->addMonthsNoOverflow(1),
    'previous' => $at('2024-03-31')->addMonthsNoOverflow(-1),
    'leapOverflow' => $leap->addYears(1),
    'leapClamp' => $leap->addYearsNoOverflow(-1),
    'spring' => $at('2025-03-08')->addWeeks(1),
    'fall' => $at('2025-11-08')->addWeeks(-1),
];
echo json_encode(array_map(static fn ($date) => $date->format('Y-m-d H:i:s.uP'), $dates), JSON_THROW_ON_ERROR);
