<?php
declare(strict_types=1);
namespace App;

use Hyperf\Context\Context;

final class Trace
{
    public static function add(string $label): void
    {
        $values = Context::get('steps', []);
        $values[] = $label;
        Context::set('steps', $values);
    }
}
