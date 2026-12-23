<?php
declare(strict_types=1);

namespace Probe;

use Hyperf\Cache\Annotation\Cacheable;
use Hyperf\Cache\Annotation\CacheEvict;
use Hyperf\Cache\CacheManager;
use Hyperf\Config\Annotation\Value;
use Hyperf\DbConnection\Annotation\Transactional;
use Hyperf\DbConnection\Db;
use Hyperf\Di\Annotation\Inject;
use Hyperf\Retry\Annotation\Retry;
use RuntimeException;

final class Rules
{
    #[Inject]
    public CacheManager $cache;

    #[Value('databases.default.driver')]
    public string $driver;

    public int $reads = 0;
    public int $tries = 0;
    public array $events = [];
    public array $txLevels = [];
    public array $eviction = [];

    public function __construct(public CacheManager $viaConstructor)
    {
    }

    public function callInternal(string $id, bool $fail): void
    {
        $this->save($id, $fail);
    }

    #[Transactional]
    public function save(string $id, bool $fail): void
    {
        $this->txLevels[] = Db::transactionLevel();
        Db::insert('INSERT INTO leads(tenant,id,created_us) VALUES(?,?,?)', ['probe', $id, 1]);
        Db::insert('INSERT INTO outbox(tenant,id,version) VALUES(?,?,?)', ['probe', $id, $fail ? 0 : 1]);
    }

    #[Cacheable(prefix: 'A', value: '#{id}', ttl: 60)]
    public function readA(string $id): int
    {
        return ++$this->reads;
    }

    #[Cacheable(prefix: 'B', value: '#{id}', ttl: 60)]
    public function readB(string $id): int
    {
        return ++$this->reads;
    }

    #[CacheEvict(prefix: 'A', value: '#{id}')]
    #[CacheEvict(prefix: 'B', value: '#{id}')]
    public function removeThenThrow(string $id): void
    {
        $driver = $this->cache->getDriver();
        $this->eviction = [$driver->has('A:' . $id), $driver->has('B:' . $id)];
        throw new RuntimeException('intentional');
    }

    #[Retry(maxAttempts: 2, base: 0)]
    public function retryOnce(): int
    {
        if (++$this->tries === 1) {
            throw new RuntimeException('retry');
        }
        return $this->tries;
    }

    public function around(): void
    {
        $this->events[] = 'method';
    }
}
