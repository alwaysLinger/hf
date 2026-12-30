<?php

declare(strict_types=1);

namespace Probe;

use Hyperf\Command\Annotation\Command;
use Symfony\Component\Console\Input\InputInterface;
use Symfony\Component\Console\Output\OutputInterface;

#[Command(name: 'demo:ping')]
final class Ping extends \Symfony\Component\Console\Command\Command
{
    protected function execute(InputInterface $input, OutputInterface $output): int
    {
        $output->write('pong');
        return 0;
    }
}
