<?php
declare(strict_types=1);

use Hyperf\Coordinator\Constants;
use Hyperf\Coordinator\CoordinatorManager;
use Hyperf\Retry\Policy\BudgetRetryPolicy;
use Hyperf\Retry\RetryBudget;
use Hyperf\Retry\RetryContext;

require getenv('HYPERF_PHP_HOME') . '/root/vendor/autoload.php';

// Hyperf credits one token per start. A retry costs two tokens at 50%.
// No yield between probes, so the periodic refill cannot affect the result.
Swoole\Coroutine\run(static function () {
    try {
        $budget = new RetryBudget(10, 1, 0.5);
        $policy = new BudgetRetryPolicy($budget);
        $call = $policy->start(new RetryContext());
        if (!$policy->canRetry($call)) {
            throw new RuntimeException('first attempt rejected');
        }
        $call['lastResult'] = false;
        if (!$policy->canRetry($call) || !$policy->canRetry($call)) {
            throw new RuntimeException('budget check consumed a retry');
        }
        $policy->beforeRetry($call);
        if ($policy->canRetry($call) || !$call['retryExhausted']) {
            throw new RuntimeException('expected exhausted retry budget');
        }
        $next = $policy->start(new RetryContext());
        if (!$policy->canRetry($next) || !$budget->consume() || $budget->consume()) {
            throw new RuntimeException('unexpected credit after next start');
        }
        echo "Hyperf RetryBudget: first attempt, dry run, exhaustion and credit verified\n";
    } finally {
        CoordinatorManager::until(Constants::WORKER_EXIT)->resume();
    }
});
