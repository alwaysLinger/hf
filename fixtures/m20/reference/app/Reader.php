<?php

declare(strict_types=1);

namespace M20Reference;

use Hyperf\Di\Annotation\Inject;

class Reader
{
    #[Inject]
    public Store $repo;

    #[Inject]
    public Primary $impl;
}
