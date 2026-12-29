<?php
declare(strict_types=1);
namespace App;

use Hyperf\Contract\ConfigInterface;
use Hyperf\Context\Context;

final class Greeter implements Greeting
{
    public function __construct(private ConfigInterface $config) {}

    public function render(string $name): string
    {
        return $this->config->get('greeting.prefix', 'default') . ' ' . $name . '/' . Context::get('id');
    }
}
