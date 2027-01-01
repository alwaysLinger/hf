<?php

declare(strict_types=1);

use Carbon\CarbonImmutable;
use Carbon\CarbonInterval;
use Carbon\CarbonPeriod;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

$at = static fn (string $date) => CarbonImmutable::parse("$date 12:00", 'America/New_York');
$jan = $at('2025-01-31');
$day = CarbonInterval::day();
$period = CarbonPeriod::create($at('2025-03-07'), $day, $at('2025-03-12'));
$dates = static fn (CarbonPeriod $p) => array_map(static fn ($d) => $d->format('c'), $p->toArray());

echo json_encode([
    'overflow' => $jan->add(CarbonInterval::month())->format('c'),
    'clamped' => $jan->addMonthNoOverflow()->format('c'),
    'spring' => $at('2025-03-08')->add($day)->format('c'),
    'daily' => $dates($period),
    'weekdays' => $dates($period->excludeStartDate()->excludeEndDate()->filter('isWeekday')),
], JSON_THROW_ON_ERROR);
