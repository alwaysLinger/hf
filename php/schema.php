<?php
declare(strict_types=1);
use Hyperf\Contract\ConfigInterface;
use Hyperf\Database\ConnectionResolverInterface;
use Hyperf\MigrationGenerator\MigrationGenerator;
use Hyperf\Database\Commands\ModelOption;
use Hyperf\Database\Model\Register;

function schemaProbe($container): array {
    $g = new MigrationGenerator($container->get(ConnectionResolverInterface::class),$container->get(ConfigInterface::class));
    $opt=new ModelOption();
    $opt->setPool('default');
    $table='m3_orders';
    $snapshot=$g->getTableData($opt,$table);
    $dir='temp-'.bin2hex(random_bytes(8));
    $path=BASE_PATH.'/'.$dir;
    mkdir($path,0700);
    try {
        $g->generate('default',$dir,$table);
        $files=glob($path.'/*.php');
        if(count($files)!==1) throw new LogicException('expected one migration');
        $src=file_get_contents($files[0]);
        // Only run the fresh lab migration's up method against a new table.
        if (substr_count($src,"Schema::create('m3_orders',")!==1) throw new LogicException('unexpected stub');
        $copy=str_replace("Schema::create('m3_orders',","Schema::create('m3_phpcopy',",$src);
        file_put_contents($path.'/copy.php',$copy);
        require $path.'/copy.php';
        (new CreateM3OrdersTable())->up();
        return ['code'=>$src,'column_count'=>count($snapshot->getColumns()),'index_parts'=>count($snapshot->getIndexes())];
    } finally {
        foreach(glob($path.'/*.php') as $f) unlink($f);
        rmdir($path);
    }
}
