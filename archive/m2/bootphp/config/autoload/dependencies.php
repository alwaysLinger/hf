<?php
declare(strict_types=1);

// Only the external runtime is wired here. The two application packages are
// discovered from this fixture's composer.lock by Hyperf itself.
return array_replace(
    (new Hyperf\Config\ConfigProvider())()['dependencies'],
    (new Hyperf\Event\ConfigProvider())()['dependencies'],
    (new Hyperf\Framework\ConfigProvider())()['dependencies'],
);
