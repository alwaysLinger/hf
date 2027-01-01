<?php

declare(strict_types=1);

use Carbon\CarbonImmutable;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

$at = static fn (string $date) => CarbonImmutable::parse($date, 'America/New_York');
$jan = $at('2025-01-31 12:00');
$feb = $at('2025-02-28 12:00');
$saturday = $at('2025-03-08 12:00');
$cases = [
    'midnight' => [$at('2025-01-06 23:59'), $at('2025-01-07 00:01')],
    'sameDay' => [$at('2025-01-06 00:00'), $at('2025-01-06 23:00')],
    'spring' => [$at('2025-03-09 00:00'), $at('2025-03-10 00:00')],
    'fall' => [$at('2025-11-02 00:00'), $at('2025-11-03 00:00')],
    'monthEnd' => [$jan, $feb],
    'reverse' => [$feb, $jan],
    'nextWeekday' => [$saturday, $saturday->addWeekdays(1)],
    'lastWeekday' => [$saturday, $saturday->addWeekdays(-1)],
];

$differences = [];
foreach ($cases as $name => [$start, $end]) {
    $differences[$name] = [
        'start' => $start->format('c'),
        'end' => $end->format('c'),
        'hours' => $start->diffInHours($end),
        'days' => $start->diffInDays($end),
        'months' => $start->diffInMonths($end),
        'weekdays' => $start->diffInWeekdays($end),
    ];
}
echo json_encode($differences, JSON_THROW_ON_ERROR);
