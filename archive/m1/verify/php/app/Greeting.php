<?php
declare(strict_types=1);
namespace App;

interface Greeting
{
    public function render(string $name): string;
}
