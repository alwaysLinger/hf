<?php

declare(strict_types=1);

use Carbon\CarbonImmutable;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

$at = static fn (string $date) => CarbonImmutable::parse("$date 12:34:56.123456", 'America/New_York');
$jan = $at('2025-01-31');
$leap = $at('2024-02-29');
$spring = $at('2025-03-09')->startOfDay();
$fall = $at('2025-11-02')->startOfDay();
$week = $at('2025-01-01')->startOfWeek(CarbonImmutable::MONDAY);
$month = $leap->startOfMonth();
$quarter = $at('2024-12-31')->startOfQuarter();
$year = $leap->startOfYear();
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
    // Each upper bound is the start of the next period.
    'springStart' => $spring,
    'springEnd' => $spring->addDay(),
    'fallStart' => $fall,
    'fallEnd' => $fall->addDay(),
    'weekStart' => $week,
    'weekEnd' => $week->addWeek(),
    'monthStart' => $month,
    'monthEnd' => $month->addMonth(),
    'quarterStart' => $quarter,
    'quarterEnd' => $quarter->addQuarter(),
    'yearStart' => $year,
    'yearEnd' => $year->addYear(),
];
echo json_encode(array_map(static fn ($date) => $date->format('Y-m-d H:i:s.uP'), $dates), JSON_THROW_ON_ERROR);
