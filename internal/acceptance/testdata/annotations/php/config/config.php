<?php

// Three optional providers are not dependencies of the reference skeleton.
return [
    'aspects' => getenv('PROBE_NO_PROVIDERS') ? [] : array_merge(
        (new Hyperf\RateLimit\ConfigProvider())()['aspects'],
        (new Hyperf\AsyncQueue\ConfigProvider())()['aspects'],
        (new Hyperf\CircuitBreaker\ConfigProvider())()['aspects'],
    ),
    'crontab' => ['enable' => true],
    'cache' => ['default' => ['driver' => Hyperf\Cache\Driver\CoroutineMemoryDriver::class]],
    'async_queue' => ['demo' => ['driver' => Probe\RecordingDriver::class]],
];
