<?php
declare(strict_types=1);

namespace App\Service;

use Hyperf\DbConnection\Db;
use PDO;
use RuntimeException;
use Throwable;
use WeakMap;

final class LeadStore
{
    private array $sql;
    private WeakMap $initialized;

    public function __construct()
    {
        $this->initialized = new WeakMap();
        $this->sql = array_values(array_filter(
            file(BASE_PATH . '/queries.sql', FILE_IGNORE_NEW_LINES | FILE_SKIP_EMPTY_LINES),
            static fn(string $line) => !str_starts_with(trim($line), '--')
        ));
        if (count($this->sql) !== 5) {
            throw new RuntimeException('Expected five shared SQL statements.');
        }
    }

    private function connection(): PDO
    {
        // Hyperf binds a pooled connection to this coroutine and releases it on exit.
        $pdo = Db::connection()->getPdo();
        if (!isset($this->initialized[$pdo])) {
            $pdo->setAttribute(PDO::ATTR_ERRMODE, PDO::ERRMODE_EXCEPTION);
            $pdo->exec('PRAGMA busy_timeout=5000; PRAGMA synchronous=NORMAL; PRAGMA foreign_keys=ON;');
            $this->initialized[$pdo] = true;
        }
        return $pdo;
    }

    public function submit(string $tenant, string $id, bool $fail): bool
    {
        $pdo = $this->connection();
        // BEGIN IMMEDIATE matches the Go experiment. A separate probe exercises #[Transactional].
        $pdo->exec('BEGIN IMMEDIATE');
        try {
            $q = $pdo->prepare($this->sql[0]);
            $q->execute([$tenant, $id, (int) (microtime(true) * 1000000)]);
            $created = $q->rowCount() === 1;
            if ($created) {
                $pdo->prepare($this->sql[1])->execute([$tenant, $id, $fail ? 0 : 1]);
            }
            $pdo->exec('COMMIT');
            return $created;
        } catch (Throwable $e) {
            $pdo->exec('ROLLBACK');
            throw $e;
        }
    }

    public function consume(): bool
    {
        $pdo = $this->connection();
        $now = (int) (microtime(true) * 1000000);
        $claim = $pdo->prepare($this->sql[2]);
        $claim->execute([$now + 5000000, $now]);
        $row = $claim->fetch(PDO::FETCH_NUM);
        $claim->closeCursor();
        if (!$row) {
            return false;
        }
        [$tenant, $id, $attempts] = $row;
        $pdo->prepare($this->sql[3])->execute([$tenant, $id, (int) (microtime(true) * 1000000)]);
        $ack = $pdo->prepare($this->sql[4]);
        $ack->execute([$tenant, $id, $attempts]);
        if ($ack->rowCount() !== 1) {
            throw new RuntimeException('Stale lease.');
        }
        return true;
    }
}
