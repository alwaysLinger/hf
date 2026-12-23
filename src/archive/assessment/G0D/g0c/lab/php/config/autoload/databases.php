<?php
declare(strict_types=1);
return [
    'default' => [
        'driver' => 'sqlite',
        'database' => getenv('DB_PATH'),
        'prefix' => '',
        'foreign_key_constraints' => true,
        'pool' => [
            'min_connections' => 1, 'max_connections' => 1,
            'connect_timeout' => 5, 'wait_timeout' => 5,
            'heartbeat' => -1, 'max_idle_time' => 600,
        ],
    ],
];
